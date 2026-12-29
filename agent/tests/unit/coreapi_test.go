package unit_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"solvio-agent/internal/config"
	"solvio-agent/internal/coreapi"
	"solvio-agent/internal/schemas"
)

const testAgentSecret = "test-agent-to-core-secret-xyz"

func newTestCoreClient(t *testing.T, baseURL string, opts ...coreapi.Option) *coreapi.HTTPClient {
	t.Helper()
	cfg := config.Config{
		CoreBackendBaseURL:           baseURL,
		AgentToCoreSecret:            testAgentSecret,
		CoreAPITimeout:               3 * time.Second,
		CoreAPIConnectTimeout:        1 * time.Second,
		CoreAPIResponseHeaderTimeout: 2 * time.Second,
	}
	defaultOpts := []coreapi.Option{
		coreapi.WithRetryPolicy(coreapi.RetryPolicy{
			MaxRetries: 2,
			BaseDelay:  5 * time.Millisecond,
			MaxDelay:   20 * time.Millisecond,
		}),
	}
	defaultOpts = append(defaultOpts, opts...)
	c, err := coreapi.NewHTTPClient(cfg, defaultOpts...)
	require.NoError(t, err)
	return c
}

func TestCoreAPIClientAllNineMethods(t *testing.T) {
	t.Parallel()

	var (
		mu       sync.Mutex
		recorded = map[string][]byte{}
		headers  = map[string]http.Header{}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		key := r.Method + " " + r.URL.Path
		mu.Lock()
		recorded[key] = body
		headers[key] = r.Header.Clone()
		mu.Unlock()

		assert.Equal(t, testAgentSecret, r.Header.Get(coreapi.HeaderAgentServiceKey))
		assert.NotEmpty(t, r.Header.Get(coreapi.HeaderRequestID))
		assert.Equal(t, "application/json", r.Header.Get("Accept"))

		w.Header().Set("Content-Type", "application/json")
		switch key {
		case "GET /internal/v1/agent-tools/cases/" + testUUID1 + "/context":
			_, _ = w.Write([]byte(`{"case":{"id":"` + testUUID1 + `","caseNumber":"SV-2026-0001","caseType":"MISSING_COMPONENT","description":"Missing leg","status":"INVESTIGATING","componentId":null,"affectedQuantity":1,"requestedEvidenceType":null,"evidenceRequestNote":null},"order":{"id":"` + testUUID2 + `","orderNumber":"ORD-1","purchasedAt":"2026-12-01T00:00:00Z","deliveredAt":null,"serviceAreaCode":"JKT-SOUTH"},"orderItem":{"id":"` + testUUID3 + `","quantity":1,"product":{"id":"` + testUUID1 + `","sku":"TBL-1","name":"Table","category":"TABLE"},"components":[{"id":"` + testUUID2 + `","sku":"LEG-1","name":"Leg","quantityPerProduct":4,"requiresTechnician":false}]},"evidence":[]}`))
		case "GET /internal/v1/agent-tools/cases/" + testUUID1 + "/evidence-status":
			_, _ = w.Write([]byte(`{"caseType":"MISSING_COMPONENT","satisfied":true,"requiredEvidence":[],"availableEvidence":[],"missingEvidence":[],"requestedEvidenceType":null,"instructionForAgent":"Proceed."}`))
		case "POST /internal/v1/agent-tools/warranty/evaluate":
			_, _ = w.Write([]byte(`{"result":"ELIGIBLE","policyId":"` + testUUID2 + `","reasonCode":"WITHIN_WARRANTY_PERIOD","reason":"Covered","warrantyEndsAt":"2027-12-01T00:00:00Z"}`))
		case "POST /internal/v1/agent-tools/inventory/search":
			_, _ = w.Write([]byte(`{"componentId":"` + testUUID2 + `","requestedQuantity":1,"candidates":[{"warehouseId":"` + testUUID3 + `","warehouseCode":"WH-1","warehouseName":"Jakarta","serviceAreaCode":"JKT-SOUTH","quantityAvailable":5,"canFulfill":true,"priority":1}]}`))
		case "POST /internal/v1/agent-tools/service-slots/search":
			_, _ = w.Write([]byte(`{"slots":[{"serviceSlotId":"` + testUUID3 + `","serviceAreaCode":"JKT-SOUTH","startsAt":"2027-01-19T02:00:00Z","endsAt":"2027-01-19T03:00:00Z","availableCapacity":1}]}`))
		case "POST /internal/v1/agent-tools/cases/" + testUUID1 + "/evidence-requests":
			_, _ = w.Write([]byte(`{"recorded":true,"caseStatus":"WAITING_FOR_EVIDENCE","requestedEvidenceType":"DAMAGE_PHOTO"}`))
		case "POST /internal/v1/agent-runs/" + testUUID1 + "/events":
			_, _ = w.Write([]byte(`{"id":"` + testUUID3 + `","agentRunId":"` + testUUID1 + `","eventId":"` + testUUID2 + `","sequenceNo":1,"eventType":"FACT_IDENTIFIED","summary":"ok","createdAt":"2026-12-25T12:00:00Z"}`))
		case "POST /internal/v1/agent-runs/" + testUUID1 + "/proposals":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"` + testUUID3 + `","caseId":"` + testUUID2 + `","agentRunId":"` + testUUID1 + `","proposalType":"SHIP_REPLACEMENT_COMPONENT","status":"PENDING_APPROVAL","summary":"Ship replacement","rationale":"Eligible","supportingFacts":[],"action":{"type":"SHIP_REPLACEMENT_COMPONENT"},"createdAt":"2026-12-25T12:00:00Z","duplicate":false}`))
		case "PATCH /internal/v1/agent-runs/" + testUUID1 + "/status":
			_, _ = w.Write([]byte(`{"id":"` + testUUID1 + `","caseId":"` + testUUID2 + `","status":"FAILED","failureCode":"INTERNAL_ERROR","failureMessage":"boom","createdAt":"2026-12-25T12:00:00Z"}`))
		default:
			t.Errorf("unexpected request: %s", key)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := newTestCoreClient(t, srv.URL)
	ctx := coreapi.WithRequestID(context.Background(), "req-123\r\nInjected")

	// 1. GetCaseContext
	cc, err := client.GetCaseContext(ctx, testUUID1)
	require.NoError(t, err)
	assert.Equal(t, "SV-2026-0001", cc.Case.CaseNumber)
	assert.Equal(t, "req-123  Injected", headers["GET /internal/v1/agent-tools/cases/"+testUUID1+"/context"].Get(coreapi.HeaderRequestID))

	// 2. GetEvidenceStatus
	es, err := client.GetEvidenceStatus(ctx, testUUID1)
	require.NoError(t, err)
	assert.True(t, es.Satisfied)

	// 3. EvaluateWarranty
	wr, err := client.EvaluateWarranty(ctx, testUUID1)
	require.NoError(t, err)
	assert.Equal(t, schemas.WarrantyResultEligible, wr.Result)
	assert.JSONEq(t, `{"caseId":"`+testUUID1+`"}`, string(recorded["POST /internal/v1/agent-tools/warranty/evaluate"]))

	// 4. SearchInventory (verify explicit includeAlternatives: false)
	inv, err := client.SearchInventory(ctx, schemas.InventorySearchRequest{
		CaseID:              testUUID1,
		ComponentID:         testUUID2,
		Quantity:            1,
		IncludeAlternatives: false,
	})
	require.NoError(t, err)
	require.Len(t, inv.Candidates, 1)
	assert.Contains(t, string(recorded["POST /internal/v1/agent-tools/inventory/search"]), `"includeAlternatives":false`)

	// 5. SearchServiceSlots
	slots, err := client.SearchServiceSlots(ctx, schemas.ServiceSlotSearchRequest{
		CaseID:          testUUID1,
		ServiceAreaCode: "JKT-SOUTH",
		FromDate:        "2027-01-17T00:00:00.000Z",
		ToDate:          "2027-03-03T23:59:59.000Z",
	})
	require.NoError(t, err)
	require.Len(t, slots.Slots, 1)

	// 6. RequestAdditionalEvidence
	evReq, err := client.RequestAdditionalEvidence(ctx, testUUID1, schemas.EvidenceRequestCreate{
		RequestType:               schemas.EvidenceTypeDamagePhoto,
		MessageForCustomerService: "Please upload a clear damage photo.",
	})
	require.NoError(t, err)
	assert.True(t, evReq.Recorded)
	assert.Equal(t, schemas.CaseStatusWaitingForEvidence, evReq.CaseStatus)

	// 7. RecordAgentEvent (verify secret/email scrubbing & consistent omitempty on empty Details)
	toolName := "evaluate_warranty"
	ev, err := client.RecordAgentEvent(ctx, testUUID1, schemas.AgentEventCreate{
		EventID:   testUUID2,
		EventType: schemas.AgentEventFactIdentified,
		ToolName:  &toolName,
		Summary:   "Contact alice@example.com with " + testAgentSecret,
		Details:   map[string]any{},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, ev.SequenceNo)
	evBody := string(recorded["POST /internal/v1/agent-runs/"+testUUID1+"/events"])
	assert.NotContains(t, evBody, "alice@example.com")
	assert.NotContains(t, evBody, testAgentSecret)
	assert.NotContains(t, evBody, `"details":`)

	// Also verify non-empty Details map is redacted before transmission.
	_, err = client.RecordAgentEvent(ctx, testUUID1, schemas.AgentEventCreate{
		EventID:   testUUID2,
		EventType: schemas.AgentEventFactIdentified,
		ToolName:  &toolName,
		Summary:   "Warranty check succeeded",
		Details:   map[string]any{"email": "bob@example.com", "note": "secret " + testAgentSecret, "runId": testUUID1},
	})
	require.NoError(t, err)
	evDetailsBody := string(recorded["POST /internal/v1/agent-runs/"+testUUID1+"/events"])
	assert.NotContains(t, evDetailsBody, "bob@example.com")
	assert.NotContains(t, evDetailsBody, testAgentSecret)
	assert.Contains(t, evDetailsBody, testUUID1)
	assert.Contains(t, evDetailsBody, `"email":"[REDACTED]"`)

	// 8. SubmitProposal (nil EvidenceIDs -> [])
	prop := validReplacementProposal()
	prop.EvidenceIDs = nil
	pd, err := client.SubmitProposal(ctx, testUUID1, prop)
	require.NoError(t, err)
	assert.Equal(t, schemas.ProposalStatusPendingApproval, pd.Status)
	assert.False(t, pd.IsDuplicate())
	assert.Contains(t, string(recorded["POST /internal/v1/agent-runs/"+testUUID1+"/proposals"]), `"evidenceIds":[]`)

	// 9. UpdateAgentRunStatus (verify failureMessage redaction)
	fCode := "INTERNAL_ERROR"
	fMsg := "failed with " + testAgentSecret
	sum, err := client.UpdateAgentRunStatus(ctx, testUUID1, schemas.AgentRunStatusUpdate{
		Status:         schemas.AgentRunStatusFailed,
		FailureCode:    &fCode,
		FailureMessage: &fMsg,
	})
	require.NoError(t, err)
	assert.Equal(t, schemas.AgentRunStatusFailed, sum.Status)
	statusBody := string(recorded["PATCH /internal/v1/agent-runs/"+testUUID1+"/status"])
	assert.NotContains(t, statusBody, testAgentSecret)
}

func TestCoreAPIPreflightValidationSkipsNetwork(t *testing.T) {
	t.Parallel()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := newTestCoreClient(t, srv.URL)
	ctx := context.Background()
	badUUID := "urn:uuid:" + testUUID1

	_, err := client.GetCaseContext(ctx, badUUID)
	var ce *coreapi.ContractError
	require.ErrorAs(t, err, &ce)

	_, err = client.GetEvidenceStatus(ctx, "not-a-uuid")
	require.ErrorAs(t, err, &ce)

	_, err = client.EvaluateWarranty(ctx, "bad")
	require.ErrorAs(t, err, &ce)

	badPref := "bad-wh"
	_, err = client.SearchInventory(ctx, schemas.InventorySearchRequest{
		CaseID: testUUID1, ComponentID: testUUID2, Quantity: 1, PreferredWarehouseID: &badPref,
	})
	require.ErrorAs(t, err, &ce)

	_, err = client.SearchInventory(ctx, schemas.InventorySearchRequest{
		CaseID: testUUID1, ComponentID: testUUID2, Quantity: 0,
	})
	require.ErrorAs(t, err, &ce)

	_, err = client.SearchServiceSlots(ctx, schemas.ServiceSlotSearchRequest{
		CaseID: testUUID1, ServiceAreaCode: "", FromDate: "2027-01-01T00:00:00Z", ToDate: "2027-01-02T00:00:00Z",
	})
	require.ErrorAs(t, err, &ce)

	_, err = client.SearchServiceSlots(ctx, schemas.ServiceSlotSearchRequest{
		CaseID: testUUID1, ServiceAreaCode: "JKT-SOUTH", FromDate: "2027-01-10T00:00:00Z", ToDate: "2027-01-02T00:00:00Z",
	})
	require.ErrorAs(t, err, &ce)

	_, err = client.RequestAdditionalEvidence(ctx, testUUID1, schemas.EvidenceRequestCreate{
		RequestType: schemas.EvidenceType("INVALID"), MessageForCustomerService: "valid message",
	})
	require.ErrorAs(t, err, &ce)

	_, err = client.RequestAdditionalEvidence(ctx, testUUID1, schemas.EvidenceRequestCreate{
		RequestType: schemas.EvidenceTypeDamagePhoto, MessageForCustomerService: "hi",
	})
	require.ErrorAs(t, err, &ce)

	_, err = client.RecordAgentEvent(ctx, testUUID1, schemas.AgentEventCreate{
		EventID: "bad", EventType: schemas.AgentEventAgentNote, Summary: "ok note",
	})
	require.ErrorAs(t, err, &ce)

	badProp := validReplacementProposal()
	badProp.Action = json.RawMessage(`{"type":"SCHEDULE_TECHNICIAN","serviceSlotId":"` + testUUID1 + `"}`)
	_, err = client.SubmitProposal(ctx, testUUID1, badProp)
	require.ErrorAs(t, err, &ce)

	_, err = client.UpdateAgentRunStatus(ctx, testUUID1, schemas.AgentRunStatusUpdate{Status: schemas.AgentRunStatusQueued})
	require.ErrorAs(t, err, &ce)

	_, err = client.UpdateAgentRunStatus(ctx, testUUID1, schemas.AgentRunStatusUpdate{Status: schemas.AgentRunStatusCancelled})
	require.ErrorAs(t, err, &ce)

	assert.Equal(t, int32(0), hits.Load(), "pre-flight rejections must never hit the network")
}

func TestCoreAPISubmitProposalReplayVariants(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		status    int
		body      string
		wantDup   bool
		checkOrder bool
	}{
		{
			name:    "200 spec replay without duplicate flag",
			status:  http.StatusOK,
			body:    `{"id":"` + testUUID3 + `","caseId":"` + testUUID2 + `","agentRunId":"` + testUUID1 + `","proposalType":"SHIP_REPLACEMENT_COMPONENT","status":"PENDING_APPROVAL","summary":"s","rationale":"r","supportingFacts":[],"action":{},"createdAt":"2026-12-25T12:00:00Z"}`,
			wantDup: true,
		},
		{
			name:    "201 live NestJS replay with duplicate true",
			status:  http.StatusCreated,
			body:    `{"id":"` + testUUID3 + `","caseId":"` + testUUID2 + `","agentRunId":"` + testUUID1 + `","proposalType":"SHIP_REPLACEMENT_COMPONENT","status":"PENDING_APPROVAL","summary":"s","rationale":"r","supportingFacts":[],"action":{},"createdAt":"2026-12-25T12:00:00Z","duplicate":true}`,
			wantDup: true,
		},
		{
			name:       "201 create with duplicate false preserves evidenceIds order",
			status:     http.StatusCreated,
			body:       `{"id":"` + testUUID3 + `","caseId":"` + testUUID2 + `","agentRunId":"` + testUUID1 + `","proposalType":"SHIP_REPLACEMENT_COMPONENT","status":"PENDING_APPROVAL","summary":"s","rationale":"r","supportingFacts":[],"action":{},"createdAt":"2026-12-25T12:00:00Z","duplicate":false}`,
			wantDup:    false,
			checkOrder: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotBody string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				gotBody = string(b)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			client := newTestCoreClient(t, srv.URL)
			p := validReplacementProposal()
			p.EvidenceIDs = []string{testUUID3, testUUID1}
			res, err := client.SubmitProposal(context.Background(), testUUID1, p)
			require.NoError(t, err)
			assert.Equal(t, tc.wantDup, res.IsDuplicate())
			if tc.checkOrder {
				assert.Contains(t, gotBody, `["`+testUUID3+`","`+testUUID1+`"]`)
			}
		})
	}
}

func TestCoreAPIRecordAgentEvent201AndConflict(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, testUUID2+"/events") {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":{"code":"EVENT_ID_CONFLICT","message":"payload mismatch","requestId":"` + testUUID3 + `"}}`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"` + testUUID3 + `","agentRunId":"` + testUUID1 + `","eventId":"` + testUUID2 + `","sequenceNo":2,"eventType":"AGENT_NOTE","summary":"hello","createdAt":"2026-12-25T12:00:00Z"}`))
	}))
	defer srv.Close()

	client := newTestCoreClient(t, srv.URL)
	ev, err := client.RecordAgentEvent(context.Background(), testUUID1, schemas.AgentEventCreate{
		EventID: testUUID2, EventType: schemas.AgentEventAgentNote, Summary: "hello note",
	})
	require.NoError(t, err)
	assert.Equal(t, 2, ev.SequenceNo)

	_, err = client.RecordAgentEvent(context.Background(), testUUID2, schemas.AgentEventCreate{
		EventID: testUUID2, EventType: schemas.AgentEventAgentNote, Summary: "conflict note",
	})
	var sce *coreapi.StateConflictError
	require.ErrorAs(t, err, &sce)
	assert.Equal(t, string(schemas.ErrCodeEventIDConflict), sce.Code)
}

func TestParseErrorEnvelopeAndRetryAfter(t *testing.T) {
	t.Parallel()

	// Misleading message must NEVER override status + error.code classification.
	err := coreapi.ParseErrorEnvelope(422, 0, []byte(`{"error":{"code":"INSUFFICIENT_STOCK","message":"timeout 503 rate limit please retry","requestId":"`+testUUID1+`"}}`))
	var bre *coreapi.BusinessRejectError
	require.ErrorAs(t, err, &bre)
	assert.Equal(t, "INSUFFICIENT_STOCK", bre.Code)

	err = coreapi.ParseErrorEnvelope(422, 0, []byte(`{"error":{"code":"INVALID_EVIDENCE_REF","message":"bad ref"}}`))
	var ce *coreapi.ContractError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, "INVALID_EVIDENCE_REF", ce.Code)

	err = coreapi.ParseErrorEnvelope(409, 0, []byte(`{"error":{"code":"INVALID_STATE_TRANSITION","message":"bad"}}`))
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, "INVALID_STATE_TRANSITION", ce.Code)

	for _, code := range []string{"CASE_NOT_INVESTIGATING", "RUN_NOT_RUNNING", "PROPOSAL_ALREADY_EXISTS", "EVENT_ID_CONFLICT"} {
		err = coreapi.ParseErrorEnvelope(409, 0, []byte(`{"error":{"code":"`+code+`","message":"conflict"}}`))
		var sce *coreapi.StateConflictError
		require.ErrorAs(t, err, &sce)
		assert.Equal(t, code, sce.Code)
	}

	err = coreapi.ParseErrorEnvelope(429, 2*time.Second, []byte(`<html>rate limited</html>`))
	var te *coreapi.TransientError
	require.ErrorAs(t, err, &te)
	assert.Equal(t, 429, te.StatusCode)
	assert.Equal(t, 2*time.Second, te.RetryAfter)
	assert.NotContains(t, err.Error(), "<html>")
	assert.Contains(t, err.Error(), "RATE_LIMITED")

	err = coreapi.ParseErrorEnvelope(503, 0, nil)
	require.ErrorAs(t, err, &te)
	assert.Contains(t, err.Error(), "INTERNAL_ERROR")

	err = coreapi.ParseErrorEnvelope(404, 0, nil)
	require.ErrorAs(t, err, &bre)
	assert.Equal(t, "NOT_FOUND", bre.Code)

	for _, status := range []int{400, 401, 403, 418} {
		err = coreapi.ParseErrorEnvelope(status, 0, nil)
		require.ErrorAs(t, err, &ce)
		assert.Equal(t, status, ce.StatusCode)
	}

	// Retry-After parsing.
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	assert.Equal(t, time.Duration(0), coreapi.ParseRetryAfter("0", now))
	assert.Equal(t, 3*time.Second, coreapi.ParseRetryAfter("3", now))
	assert.Equal(t, time.Duration(0), coreapi.ParseRetryAfter("-5", now))
	assert.Equal(t, 5*time.Second, coreapi.ParseRetryAfter(now.Add(5*time.Second).Format(http.TimeFormat), now))
	assert.Equal(t, time.Duration(0), coreapi.ParseRetryAfter(now.Add(-5*time.Second).Format(http.TimeFormat), now))
	assert.Equal(t, time.Duration(0), coreapi.ParseRetryAfter("not-a-date", now))
}

func TestCoreAPIRetrySemanticsAndGuards(t *testing.T) {
	t.Parallel()

	t.Run("retries transient 503 then succeeds on attempt 3", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := attempts.Add(1)
			if n < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":{"code":"INTERNAL_ERROR","message":"temp"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result":"ELIGIBLE","policyId":null,"reasonCode":"OK","reason":"ok","warrantyEndsAt":null}`))
		}))
		defer srv.Close()

		client := newTestCoreClient(t, srv.URL)
		res, err := client.EvaluateWarranty(context.Background(), testUUID1)
		require.NoError(t, err)
		assert.Equal(t, schemas.WarrantyResultEligible, res.Result)
		assert.Equal(t, int32(3), attempts.Load())
	})

	t.Run("caps at 3 total attempts on 500", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			attempts.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		client := newTestCoreClient(t, srv.URL)
		_, err := client.EvaluateWarranty(context.Background(), testUUID1)
		var te *coreapi.TransientError
		require.ErrorAs(t, err, &te)
		assert.Equal(t, int32(3), attempts.Load())
	})

	t.Run("honors 429 Retry-After then succeeds", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if attempts.Add(1) == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result":"ELIGIBLE","policyId":null,"reasonCode":"OK","reason":"ok","warrantyEndsAt":null}`))
		}))
		defer srv.Close()

		client := newTestCoreClient(t, srv.URL)
		_, err := client.EvaluateWarranty(context.Background(), testUUID1)
		require.NoError(t, err)
		assert.Equal(t, int32(2), attempts.Load())
	})

	t.Run("zero retries on 4xx non-429", func(t *testing.T) {
		t.Parallel()
		for _, status := range []int{400, 401, 403, 404, 409, 422} {
			var attempts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				attempts.Add(1)
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"error":{"code":"CONFLICT","message":"nope"}}`))
			}))
			client := newTestCoreClient(t, srv.URL)
			_, err := client.EvaluateWarranty(context.Background(), testUUID1)
			require.Error(t, err)
			assert.Equal(t, int32(1), attempts.Load(), "status %d must not retry", status)
			srv.Close()
		}
	})

	t.Run("deadline guard skips retry sleep when Retry-After exceeds deadline", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			attempts.Add(1)
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()

		start := time.Now()
		client := newTestCoreClient(t, srv.URL)
		_, err := client.EvaluateWarranty(ctx, testUUID1)
		var te *coreapi.TransientError
		require.ErrorAs(t, err, &te)
		assert.Equal(t, int32(1), attempts.Load())
		assert.Less(t, time.Since(start), 150*time.Millisecond)
	})

	t.Run("cancelled context stops retry immediately", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		ctx, cancel := context.WithCancel(context.Background())
		err := coreapi.DoWithRetry(ctx, coreapi.RetryPolicy{
			MaxRetries: 5,
			BaseDelay:  5 * time.Second,
			MaxDelay:   5 * time.Second,
		}, func(_ int) error {
			attempts.Add(1)
			cancel()
			return &coreapi.TransientError{StatusCode: 503, Err: errors.New("boom")}
		})
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, int32(1), attempts.Load())
	})
}

func TestCoreAPIRedirectRefusalAndOversizedBody(t *testing.T) {
	t.Parallel()

	var targetHits atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL, http.StatusFound)
	}))
	defer redirectSrv.Close()

	client := newTestCoreClient(t, redirectSrv.URL)
	_, err := client.GetCaseContext(context.Background(), testUUID1)
	var ce *coreapi.ContractError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, http.StatusFound, ce.StatusCode)
	assert.Equal(t, int32(0), targetHits.Load(), "redirects must not be followed")

	bigSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pad":"` + strings.Repeat("a", (4<<20)+128) + `"}`))
	}))
	defer bigSrv.Close()

	bigClient := newTestCoreClient(t, bigSrv.URL)
	_, err = bigClient.GetCaseContext(context.Background(), testUUID1)
	require.ErrorAs(t, err, &ce)
	assert.Contains(t, ce.Message, "4 MiB")
}

func TestCoreAPIConcurrentRaceSafety(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			_, _ = w.Write([]byte(`{"caseType":"MISSING_COMPONENT","satisfied":true,"requiredEvidence":[],"availableEvidence":[],"missingEvidence":[],"requestedEvidenceType":null,"instructionForAgent":"ok"}`))
		case http.MethodPost:
			_, _ = w.Write([]byte(`{"result":"ELIGIBLE","policyId":null,"reasonCode":"OK","reason":"ok","warrantyEndsAt":null}`))
		case http.MethodPatch:
			_, _ = w.Write([]byte(`{"id":"` + testUUID1 + `","caseId":"` + testUUID2 + `","status":"RUNNING","createdAt":"2026-12-25T12:00:00Z"}`))
		}
	}))
	defer srv.Close()

	client := newTestCoreClient(t, srv.URL)
	var wg sync.WaitGroup
	errs := make(chan error, 48)
	for i := 0; i < 16; i++ {
		wg.Add(3)
		go func() {
			defer wg.Done()
			_, err := client.GetEvidenceStatus(context.Background(), testUUID1)
			errs <- err
		}()
		go func() {
			defer wg.Done()
			_, err := client.EvaluateWarranty(context.Background(), testUUID1)
			errs <- err
		}()
		go func() {
			defer wg.Done()
			_, err := client.UpdateAgentRunStatus(context.Background(), testUUID1, schemas.AgentRunStatusUpdate{Status: schemas.AgentRunStatusRunning})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
}
