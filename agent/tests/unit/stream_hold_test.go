package unit_test

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"solvio-agent/internal/agent"
	"solvio-agent/internal/config"
	"solvio-agent/internal/httpapi"
	"solvio-agent/internal/schemas"
)

func TestConfigStreamHoldDefaultsAndVercelAutoEnable(t *testing.T) {
	t.Parallel()

	cfgLocal, err := config.LoadFrom(mapLookup(map[string]string{}))
	require.NoError(t, err)
	assert.False(t, cfgLocal.AgentHoldStream)
	assert.Equal(t, 10*time.Second, cfgLocal.AgentHoldKeepalive)

	cfgVercelAsync, err := config.LoadFrom(mapLookup(map[string]string{
		"VERCEL": "1",
	}))
	require.NoError(t, err)
	assert.True(t, cfgVercelAsync.AgentHoldStream)

	cfgVercelOverrideFalse, err := config.LoadFrom(mapLookup(map[string]string{
		"VERCEL":                       "1",
		"AGENT_HOLD_STREAM":            "false",
		"AGENT_HOLD_KEEPALIVE_SECONDS": "15",
	}))
	require.NoError(t, err)
	assert.False(t, cfgVercelOverrideFalse.AgentHoldStream)
	assert.Equal(t, 15*time.Second, cfgVercelOverrideFalse.AgentHoldKeepalive)

	cfgVercelSync, err := config.LoadFrom(mapLookup(map[string]string{
		"VERCEL":               "1",
		"AGENT_EXECUTION_MODE": "sync",
	}))
	require.NoError(t, err)
	assert.False(t, cfgVercelSync.AgentHoldStream)
}

func TestDispatchStreamHoldFlushes202BeforeBackgroundCompletion(t *testing.T) {
	t.Parallel()

	runID := "11111111-1111-4111-8111-111111111111"
	caseID := "22222222-2222-4222-8222-222222222222"
	secret := "core-to-agent-secret-32chars-min!!"

	doneCh := make(chan struct{})
	var claimed atomic.Int32

	cfg := config.Config{
		CoreToAgentSecret:  secret,
		AgentExecutionMode: config.ExecutionModeAsync,
		AgentHoldStream:    false,
		AgentHoldKeepalive: 1 * time.Second,
	}

	handler := httpapi.NewHandler(httpapi.Dependencies{
		Config:      cfg,
		Metrics:     agent.NewMetrics(),
		CheckReady:  func() (bool, []string) { return true, nil },
		RunnerReady: func() bool { return true },
		Dispatch: httpapi.DispatchFuncs{
			AsyncTracked: func(gotRunID, gotCaseID string) (bool, <-chan struct{}) {
				assert.Equal(t, runID, gotRunID)
				assert.Equal(t, caseID, gotCaseID)
				if claimed.Add(1) > 1 {
					return true, nil
				}
				return false, doneCh
			},
		},
	})

	srv := httptest.NewServer(handler)
	defer srv.Close()

	reqBody := `{"runId":"` + runID + `","caseId":"` + caseID + `"}`
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/internal/v1/agent-runs", strings.NewReader(reqBody))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Core-Service-Key", secret)
	req.Header.Set("X-Solvio-Hold-Stream", "true")

	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusAccepted, resp.StatusCode)
	assert.Less(t, time.Since(start), 300*time.Millisecond, "202 headers should flush immediately")

	reader := bufio.NewReader(resp.Body)
	firstLine, err := reader.ReadBytes('\n')
	require.NoError(t, err)

	var firstPayload schemas.AgentDispatchResponse
	require.NoError(t, json.Unmarshal(firstLine, &firstPayload))
	assert.True(t, firstPayload.Accepted)
	assert.Equal(t, runID, firstPayload.RunID)
	assert.False(t, firstPayload.AlreadyRunning)

	// Confirm the stream remains open until doneCh closes.
	eofCh := make(chan error, 1)
	var tail []byte
	go func() {
		b, readErr := io.ReadAll(reader)
		tail = b
		eofCh <- readErr
	}()

	select {
	case unexpectedErr := <-eofCh:
		t.Fatalf("expected stream to stay open until background completion, got early EOF/err: %v", unexpectedErr)
	case <-time.After(120 * time.Millisecond):
	}

	close(doneCh)

	select {
	case readErr := <-eofCh:
		require.NoError(t, readErr)
	case <-time.After(500 * time.Millisecond):
		t.Fatal("stream did not finish after doneCh closed")
	}

	fullBody := append(firstLine, tail...)
	var fullPayload schemas.AgentDispatchResponse
	require.NoError(t, json.Unmarshal(fullBody, &fullPayload))
	assert.True(t, fullPayload.Accepted)
	assert.Equal(t, runID, fullPayload.RunID)

	// Duplicate dispatch should return immediately even with X-Solvio-Hold-Stream: true.
	dupReq, err := http.NewRequest(http.MethodPost, srv.URL+"/internal/v1/agent-runs", strings.NewReader(reqBody))
	require.NoError(t, err)
	dupReq.Header.Set("Content-Type", "application/json")
	dupReq.Header.Set("X-Core-Service-Key", secret)
	dupReq.Header.Set("X-Solvio-Hold-Stream", "true")

	dupResp, err := http.DefaultClient.Do(dupReq)
	require.NoError(t, err)
	defer dupResp.Body.Close()
	assert.Equal(t, http.StatusAccepted, dupResp.StatusCode)
	dupBytes, err := io.ReadAll(dupResp.Body)
	require.NoError(t, err)
	var dupPayload schemas.AgentDispatchResponse
	require.NoError(t, json.Unmarshal(dupBytes, &dupPayload))
	assert.True(t, dupPayload.AlreadyRunning)
}
