package unit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/adk/session"
	"google.golang.org/genai"

	"solvio-agent/internal/agent"
	"solvio-agent/internal/config"
	"solvio-agent/internal/coreapi"
	"solvio-agent/internal/httpapi"
	"solvio-agent/internal/schemas"
	"solvio-agent/internal/tools"
)

func TestAllowedToolSetExactlyNine(t *testing.T) {
	names := tools.AllowedToolNames()
	expected := []string{
		"evaluate_warranty",
		"get_case_context",
		"get_evidence_status",
		"record_agent_event",
		"request_additional_evidence",
		"search_inventory",
		"search_service_slots",
		"submit_resolution_proposal",
		"update_agent_run_status",
	}
	assert.Equal(t, expected, names)
	assert.False(t, tools.IsAllowedTool("approve_proposal_directly"))
	assert.False(t, tools.IsAllowedTool("execute_sql"))
	assert.False(t, tools.IsAllowedTool("download_evidence"))
	assert.Len(t, tools.ToolCatalog(), 9)
}

func TestIdempotencyRegistryAtomicSingleClaim(t *testing.T) {
	reg := agent.NewIdempotencyRegistry()
	const runID = "11111111-1111-4111-8111-111111111111"

	var claimedCount atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if reg.TryClaim(runID) {
				claimedCount.Add(1)
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, int32(1), claimedCount.Load())

	reg.SetStatus(runID, schemas.AgentRunStatusCompleted)
	st, ok := reg.GetStatus(runID)
	require.True(t, ok)
	assert.Equal(t, schemas.AgentRunStatusCompleted, st)
}

func TestMapADKEventSuppressesThoughtsAndRawProse(t *testing.T) {
	r := coreapi.NewRedactor("super-secret-xyz")
	runID := "22222222-2222-4222-8222-222222222222"

	assert.Nil(t, agent.MapADKEvent(runID, nil, r))
	partialEv := session.NewEvent("")
	partialEv.Partial = true
	partialEv.ErrorCode = "ERR"
	assert.Nil(t, agent.MapADKEvent(runID, partialEv, r))
	assert.Nil(t, agent.MapADKEvent(runID, session.NewEvent(""), r))

	proseEvent := session.NewEvent("inv-1")
	proseEvent.Content = genai.NewContentFromParts([]*genai.Part{
		{Text: "hidden reasoning", Thought: true},
		{Text: "visible prose"},
	}, genai.RoleModel)
	assert.Nil(t, agent.MapADKEvent(runID, proseEvent, r))

	errEvent := session.NewEvent("inv-2")
	errEvent.ErrorCode = "RATE_LIMIT super-secret-xyz"
	mapped := agent.MapADKEvent(runID, errEvent, r)
	require.NotNil(t, mapped)
	assert.Equal(t, schemas.AgentEventAgentNote, mapped.EventType)
	assert.Equal(t, runID, mapped.Details["runId"])
	assert.NotContains(t, mapped.Summary, "super-secret-xyz")
	assert.NotContains(t, mapped.Details["errorCode"], "super-secret-xyz")
}

func TestHTTPAPIDispatchAuthAndValidation(t *testing.T) {
	cfg := config.Config{
		AppEnv:             "test",
		GeminiAPIKey:       "test-gemini-key-value",
		GeminiModel:        "gemini-2.5-flash",
		AgentToCoreSecret:  "test-a2c-secret-value",
		CoreToAgentSecret:  "test-c2a-secret-value",
		CoreBackendBaseURL: "http://127.0.0.1:3000",
		AgentMaxIterations: 12,
		AgentMaxToolCalls:  24,
		AgentMaxConcurrency: 2,
		AgentRunTimeout:    180 * time.Second,
		CoreAPITimeout:     10 * time.Second,
		AgentShutdownTimeout: 10 * time.Second,
		AgentExecutionMode: config.ExecutionModeAsync,
	}

	var calls atomic.Int32
	handler := httpapi.NewHandler(httpapi.Dependencies{
		Config:      cfg,
		Metrics:     agent.NewMetrics(),
		CheckReady:  cfg.IsReady,
		RunnerReady: func() bool { return true },
		Dispatch: httpapi.DispatchFuncs{
			Async: func(runID, caseID string) bool {
				return calls.Add(1) > 1
			},
		},
	})

	runID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	caseID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	body := `{"runId":"` + runID + `","caseId":"` + caseID + `"}`

	// Reject missing key
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/agent-runs", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Reject outbound Agent key on inbound endpoint
	req = httptest.NewRequest(http.MethodPost, "/internal/v1/agent-runs", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent-Service-Key", cfg.AgentToCoreSecret)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Accept valid first dispatch -> 202 alreadyRunning: false
	req = httptest.NewRequest(http.MethodPost, "/internal/v1/agent-runs", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Core-Service-Key", cfg.CoreToAgentSecret)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusAccepted, rec.Code)
	var resp1 schemas.AgentDispatchResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp1))
	assert.True(t, resp1.Accepted)
	assert.False(t, resp1.AlreadyRunning)

	// Duplicate dispatch -> 202 alreadyRunning: true
	req = httptest.NewRequest(http.MethodPost, "/internal/v1/agent-runs", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Core-Service-Key", cfg.CoreToAgentSecret)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusAccepted, rec.Code)
	var resp2 schemas.AgentDispatchResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp2))
	assert.True(t, resp2.AlreadyRunning)

	// Reject unknown field
	req = httptest.NewRequest(http.MethodPost, "/internal/v1/agent-runs", strings.NewReader(`{"runId":"`+runID+`","caseId":"`+caseID+`","extra":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Core-Service-Key", cfg.CoreToAgentSecret)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Reject duplicate JSON key
	req = httptest.NewRequest(http.MethodPost, "/internal/v1/agent-runs", strings.NewReader(`{"runId":"`+runID+`","runId":"`+runID+`","caseId":"`+caseID+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Core-Service-Key", cfg.CoreToAgentSecret)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Public ops endpoints must never leak secrets
	for _, path := range []string{"/", "/styles.css", "/app.js", "/health/live", "/health/ready", "/api/meta"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		assert.Equal(t, http.StatusOK, w.Code, "path=%s", path)
		assert.NotContains(t, w.Body.String(), cfg.GeminiAPIKey)
		assert.NotContains(t, w.Body.String(), cfg.AgentToCoreSecret)
		assert.NotContains(t, w.Body.String(), cfg.CoreToAgentSecret)
	}

	// Unknown route returns 404
	r := httptest.NewRequest(http.MethodGet, "/does-not-exist", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestSystemPromptNoTemplateBracesAndToolRegistryBuilds(t *testing.T) {
	assert.NotContains(t, agent.SystemInstruction, "{caseId}")
	assert.NotContains(t, agent.SystemInstruction, "{runId}")
	assert.Contains(t, agent.SystemInstruction, "UNTRUSTED DATA")
	assert.Contains(t, agent.SystemInstruction, "DAMAGE_PHOTO")
	assert.Contains(t, agent.SystemInstruction, "includeAlternatives=true")

	cfg := config.Config{CoreBackendBaseURL: "http://127.0.0.1:3000"}
	client, err := coreapi.NewHTTPClient(cfg)
	require.NoError(t, err)
	sr := agent.NewStateRegistry()
	reg, err := tools.NewRegistry(client, sr.Lookup)
	require.NoError(t, err)
	assert.Len(t, reg.ADKTools(), 9)

	// Build singleton ADK runner with nil-safe dummy check
	ctx := context.Background()
	st := agent.NewRunState("11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", time.Now())
	sr.Put(st)
	got, ok := sr.Lookup(st.SessionID)
	require.True(t, ok)
	assert.Equal(t, st.RunID, got.GetRunID())
	_ = ctx
}
