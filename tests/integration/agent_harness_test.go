package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	adkmodel "google.golang.org/adk/model"
	"google.golang.org/genai"

	"solvio-agent/internal/app"
	"solvio-agent/internal/config"
	"solvio-agent/internal/coreapi"
	"solvio-agent/internal/schemas"
)

const (
	intCompLegID    = "44444444-4444-4444-8444-444444444401"
	intCompHingeID  = "44444444-4444-4444-8444-444444444402"
	intCompGasID    = "44444444-4444-4444-8444-444444444405"
	intWH1ID        = "55555555-5555-4555-8555-555555555501"
	intWH2ID        = "55555555-5555-4555-8555-555555555502"
	intSlot1ID      = "99999999-9999-4999-8999-999999999901"
	intEvidenceID   = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	intPolicyID     = "88888888-8888-4888-8888-888888888801"
	intProposalID   = "77777777-7777-4777-8777-777777777701"
	intOrderID      = "66666666-6666-4666-8666-666666666601"
	intOrderItemID  = "77777777-7777-4777-8777-777777777711"
	intProductID    = "33333333-3333-4333-8333-333333333301"
	intA2CSecret    = "integration-a2c-secret-token"
	intC2ASecret    = "integration-c2a-secret-token"
	intGeminiAPIKey = "integration-gemini-secret-key"
)

type scriptedStep struct {
	fnCall *genai.FunctionCall
	text   string
	err    error
}

type fakeLLM struct {
	mu     sync.Mutex
	routes map[string][]scriptedStep
	turns  map[string]int
}

func newFakeLLM() *fakeLLM {
	return &fakeLLM{
		routes: make(map[string][]scriptedStep),
		turns:  make(map[string]int),
	}
}

func (f *fakeLLM) setScript(runID string, steps ...scriptedStep) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[runID] = steps
	f.turns[runID] = 0
}

func (f *fakeLLM) Name() string { return "fake-kito-llm" }

func (f *fakeLLM) GenerateContent(_ context.Context, req *adkmodel.LLMRequest, _ bool) iter.Seq2[*adkmodel.LLMResponse, error] {
	return func(yield func(*adkmodel.LLMResponse, error) bool) {
		f.mu.Lock()
		runID := ""
		for _, c := range req.Contents {
			for _, p := range c.Parts {
				if p.Text != "" {
					for id := range f.routes {
						if strings.Contains(p.Text, id) {
							runID = id
							break
						}
					}
				}
				if runID != "" {
					break
				}
			}
			if runID != "" {
				break
			}
		}
		steps := f.routes[runID]
		idx := f.turns[runID]
		f.turns[runID] = idx + 1
		f.mu.Unlock()

		if idx >= len(steps) {
			yield(&adkmodel.LLMResponse{
				Content: genai.NewContentFromText("Done.", genai.RoleModel),
			}, nil)
			return
		}
		step := steps[idx]
		if step.err != nil {
			yield(nil, step.err)
			return
		}
		if step.fnCall != nil {
			yield(&adkmodel.LLMResponse{
				Content: genai.NewContentFromParts([]*genai.Part{
					{FunctionCall: step.fnCall},
				}, genai.RoleModel),
			}, nil)
			return
		}
		yield(&adkmodel.LLMResponse{
			Content: genai.NewContentFromText(step.text, genai.RoleModel),
		}, nil)
	}
}

type mockCore struct {
	mu               sync.Mutex
	server           *httptest.Server
	cases            map[string]schemas.CaseContext
	evidenceSatisfied map[string]bool
	warrantyResults  map[string]schemas.WarrantyResult
	invByCompAlt     map[string][]schemas.InventoryCandidate
	slotsByArea      map[string][]schemas.ServiceSlotCandidate
	runStatuses      map[string][]schemas.AgentRunStatusUpdate
	events           map[string][]schemas.AgentEventCreate
	proposals        map[string][]schemas.ResolutionProposal
	evidenceRequests map[string][]schemas.EvidenceRequestCreate
}

func newMockCore(t *testing.T) *mockCore {
	t.Helper()
	mc := &mockCore{
		cases:            make(map[string]schemas.CaseContext),
		evidenceSatisfied: make(map[string]bool),
		warrantyResults:  make(map[string]schemas.WarrantyResult),
		invByCompAlt:     make(map[string][]schemas.InventoryCandidate),
		slotsByArea:      make(map[string][]schemas.ServiceSlotCandidate),
		runStatuses:      make(map[string][]schemas.AgentRunStatusUpdate),
		events:           make(map[string][]schemas.AgentEventCreate),
		proposals:        make(map[string][]schemas.ResolutionProposal),
		evidenceRequests: make(map[string][]schemas.EvidenceRequestCreate),
	}

	mux := http.NewServeMux()
	auth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get(coreapi.HeaderAgentServiceKey) != intA2CSecret {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(schemas.ErrorEnvelope{Error: schemas.ErrorBody{Code: schemas.ErrCodeInvalidServiceKey, Message: "bad key", RequestID: "req-1"}})
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("GET /internal/v1/agent-tools/cases/{caseId}/context", auth(func(w http.ResponseWriter, r *http.Request) {
		mc.mu.Lock()
		cc, ok := mc.cases[r.PathValue("caseId")]
		mc.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(cc)
	}))

	mux.HandleFunc("GET /internal/v1/agent-tools/cases/{caseId}/evidence-status", auth(func(w http.ResponseWriter, r *http.Request) {
		caseID := r.PathValue("caseId")
		mc.mu.Lock()
		cc := mc.cases[caseID]
		sat := mc.evidenceSatisfied[caseID]
		mc.mu.Unlock()
		missing := []schemas.EvidenceType{}
		avail := []schemas.EvidenceType{}
		req := []schemas.EvidenceType{}
		if cc.Case.CaseType == schemas.CaseTypeDamagedComponent {
			req = []schemas.EvidenceType{schemas.EvidenceTypeDamagePhoto}
			if sat {
				avail = []schemas.EvidenceType{schemas.EvidenceTypeDamagePhoto}
			} else {
				missing = []schemas.EvidenceType{schemas.EvidenceTypeDamagePhoto}
			}
		}
		_ = json.NewEncoder(w).Encode(schemas.EvidenceStatusResponse{
			CaseType:          cc.Case.CaseType,
			Satisfied:         sat,
			RequiredEvidence:  req,
			AvailableEvidence: avail,
			MissingEvidence:   missing,
		})
	}))

	mux.HandleFunc("POST /internal/v1/agent-tools/warranty/evaluate", auth(func(w http.ResponseWriter, r *http.Request) {
		var req schemas.WarrantyEvaluateRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		mc.mu.Lock()
		res := mc.warrantyResults[req.CaseID]
		mc.mu.Unlock()
		if res == "" {
			res = schemas.WarrantyResultEligible
		}
		pol := intPolicyID
		ends := time.Now().UTC().Add(200 * 24 * time.Hour)
		_ = json.NewEncoder(w).Encode(schemas.WarrantyEvaluateResponse{
			Result:         res,
			PolicyID:       &pol,
			ReasonCode:     "WITHIN_WARRANTY_PERIOD",
			Reason:         "Warranty check completed",
			WarrantyEndsAt: &ends,
		})
	}))

	mux.HandleFunc("POST /internal/v1/agent-tools/inventory/search", auth(func(w http.ResponseWriter, r *http.Request) {
		var req schemas.InventorySearchRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		key := fmt.Sprintf("%s|%v", req.ComponentID, req.IncludeAlternatives)
		mc.mu.Lock()
		cands := mc.invByCompAlt[key]
		mc.mu.Unlock()
		if cands == nil {
			cands = []schemas.InventoryCandidate{}
		}
		_ = json.NewEncoder(w).Encode(schemas.InventorySearchResponse{
			ComponentID:       req.ComponentID,
			RequestedQuantity: req.Quantity,
			Candidates:        cands,
		})
	}))

	mux.HandleFunc("POST /internal/v1/agent-tools/service-slots/search", auth(func(w http.ResponseWriter, r *http.Request) {
		var req schemas.ServiceSlotSearchRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		mc.mu.Lock()
		slots := mc.slotsByArea[req.ServiceAreaCode]
		mc.mu.Unlock()
		if slots == nil {
			slots = []schemas.ServiceSlotCandidate{}
		}
		_ = json.NewEncoder(w).Encode(schemas.ServiceSlotSearchResponse{Slots: slots})
	}))

	mux.HandleFunc("POST /internal/v1/agent-tools/cases/{caseId}/evidence-requests", auth(func(w http.ResponseWriter, r *http.Request) {
		caseID := r.PathValue("caseId")
		var req schemas.EvidenceRequestCreate
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		mc.mu.Lock()
		mc.evidenceRequests[caseID] = append(mc.evidenceRequests[caseID], req)
		mc.mu.Unlock()
		rt := req.RequestType
		_ = json.NewEncoder(w).Encode(schemas.EvidenceRequestResponse{
			Recorded:              true,
			CaseStatus:            schemas.CaseStatusWaitingForEvidence,
			RequestedEvidenceType: &rt,
		})
	}))

	mux.HandleFunc("POST /internal/v1/agent-runs/{runId}/events", auth(func(w http.ResponseWriter, r *http.Request) {
		runID := r.PathValue("runId")
		var req schemas.AgentEventCreate
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		mc.mu.Lock()
		mc.events[runID] = append(mc.events[runID], req)
		seq := len(mc.events[runID])
		mc.mu.Unlock()
		_ = json.NewEncoder(w).Encode(schemas.AgentEvent{
			ID:         "ev-" + fmt.Sprint(seq),
			AgentRunID: runID,
			EventID:    req.EventID,
			SequenceNo: seq,
			EventType:  req.EventType,
			ToolName:   req.ToolName,
			Summary:    req.Summary,
			Details:    req.Details,
			CreatedAt:  time.Now().UTC(),
		})
	}))

	mux.HandleFunc("POST /internal/v1/agent-runs/{runId}/proposals", auth(func(w http.ResponseWriter, r *http.Request) {
		runID := r.PathValue("runId")
		var req schemas.ResolutionProposal
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		mc.mu.Lock()
		mc.proposals[runID] = append(mc.proposals[runID], req)
		dup := len(mc.proposals[runID]) > 1
		mc.mu.Unlock()
		// Mirror live SolvioAI-Backend quirk: HTTP 201 + undocumented duplicate flag
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(schemas.ProposalDetail{
			ID:           intProposalID,
			AgentRunID:   runID,
			ProposalType: req.ProposalType,
			Status:       schemas.ProposalStatusPendingApproval,
			Summary:      req.Summary,
			Rationale:    req.Rationale,
			Action:       req.Action,
			Duplicate:    &dup,
			CreatedAt:    time.Now().UTC(),
		})
	}))

	mux.HandleFunc("PATCH /internal/v1/agent-runs/{runId}/status", auth(func(w http.ResponseWriter, r *http.Request) {
		runID := r.PathValue("runId")
		var req schemas.AgentRunStatusUpdate
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		mc.mu.Lock()
		mc.runStatuses[runID] = append(mc.runStatuses[runID], req)
		mc.mu.Unlock()
		_ = json.NewEncoder(w).Encode(schemas.AgentRunSummary{
			ID:        runID,
			Status:    req.Status,
			CreatedAt: time.Now().UTC(),
		})
	}))

	mc.server = httptest.NewServer(mux)
	t.Cleanup(mc.server.Close)
	return mc
}

func testConfig(coreURL string, mode config.ExecutionMode) config.Config {
	return config.Config{
		AppEnv:                       "test",
		Host:                         "127.0.0.1",
		Port:                         0,
		GeminiAPIKey:                 intGeminiAPIKey,
		GeminiModel:                  "gemini-2.5-flash",
		GeminiTemperature:            0.2,
		ADKAppName:                   "solvio-agent",
		AgentUserID:                  "solvio-agent-service",
		CoreBackendBaseURL:           coreURL,
		AgentToCoreSecret:            intA2CSecret,
		CoreToAgentSecret:            intC2ASecret,
		CoreAPITimeout:               5 * time.Second,
		CoreAPIConnectTimeout:        2 * time.Second,
		CoreAPIResponseHeaderTimeout: 3 * time.Second,
		AgentMaxIterations:           12,
		AgentMaxToolCalls:            24,
		AgentRunTimeout:              30 * time.Second,
		AgentMaxConcurrency:          2,
		AgentShutdownTimeout:         5 * time.Second,
		AgentExecutionMode:           mode,
	}
}

func TestIntegrationMissingComponentReplanningAndParallelIsolation(t *testing.T) {
	mc := newMockCore(t)
	legID := intCompLegID
	gasID := intCompGasID

	case1 := "11111111-1111-4111-8111-000000000001"
	run1 := "22222222-2222-4222-8222-000000000001"
	case2 := "11111111-1111-4111-8111-000000000002"
	run2 := "22222222-2222-4222-8222-000000000002"

	mc.cases[case1] = schemas.CaseContext{
		Case: schemas.CaseContextCase{ID: case1, CaseNumber: "CASE-1", CaseType: schemas.CaseTypeMissingComponent, Description: "Missing table leg", Status: schemas.CaseStatusInvestigating, ComponentID: &legID, AffectedQuantity: 1},
		Order: schemas.CaseContextOrder{ID: intOrderID, OrderNumber: "ORD-DEMO-001", ServiceAreaCode: "JKT-SOUTH"},
		OrderItem: schemas.CaseContextOrderItem{
			ID: intOrderItemID, Quantity: 1,
			Product:    schemas.ProductRef{ID: intProductID, SKU: "TABLE-001", Name: "Meja Modular A", Category: "TABLE"},
			Components: []schemas.ComponentRef{{ID: intCompLegID, SKU: "LEG-001", Name: "Kaki meja", QuantityPerProduct: 4, RequiresTechnician: false}},
		},
		Evidence: []schemas.EvidenceMetadata{},
	}
	mc.evidenceSatisfied[case1] = true
	mc.warrantyResults[case1] = schemas.WarrantyResultEligible
	mc.invByCompAlt[intCompLegID+"|false"] = []schemas.InventoryCandidate{
		{WarehouseID: intWH1ID, WarehouseCode: "WH-JKT-01", QuantityAvailable: 0, CanFulfill: false, Priority: 1},
	}
	mc.invByCompAlt[intCompLegID+"|true"] = []schemas.InventoryCandidate{
		{WarehouseID: intWH1ID, WarehouseCode: "WH-JKT-01", QuantityAvailable: 0, CanFulfill: false, Priority: 1},
		{WarehouseID: intWH2ID, WarehouseCode: "WH-JKT-02", QuantityAvailable: 5, CanFulfill: true, Priority: 2},
	}

	mc.cases[case2] = schemas.CaseContext{
		Case: schemas.CaseContextCase{ID: case2, CaseNumber: "CASE-2", CaseType: schemas.CaseTypeDamagedComponent, Description: "Damaged chair gas lift", Status: schemas.CaseStatusInvestigating, ComponentID: &gasID, AffectedQuantity: 1},
		Order: schemas.CaseContextOrder{ID: intOrderID, OrderNumber: "ORD-DEMO-002", ServiceAreaCode: "JKT-SOUTH"},
		OrderItem: schemas.CaseContextOrderItem{
			ID: intOrderItemID, Quantity: 1,
			Product:    schemas.ProductRef{ID: intProductID, SKU: "CHAIR-001", Name: "Kursi Kerja B", Category: "CHAIR"},
			Components: []schemas.ComponentRef{{ID: intCompGasID, SKU: "CHAIR-GAS-LIFT", Name: "Gas lift kursi", QuantityPerProduct: 1, RequiresTechnician: true}},
		},
		Evidence: []schemas.EvidenceMetadata{{ID: intEvidenceID, EvidenceType: schemas.EvidenceTypeDamagePhoto, MimeType: "image/jpeg", FileSizeBytes: 2048}},
	}
	mc.evidenceSatisfied[case2] = true
	mc.warrantyResults[case2] = schemas.WarrantyResultEligible
	mc.slotsByArea["JKT-SOUTH"] = []schemas.ServiceSlotCandidate{
		{ServiceSlotID: intSlot1ID, ServiceAreaCode: "JKT-SOUTH", StartsAt: time.Now().UTC().Add(48 * time.Hour), EndsAt: time.Now().UTC().Add(49 * time.Hour), AvailableCapacity: 1},
	}

	llm := newFakeLLM()
	llm.setScript(run1,
		scriptedStep{fnCall: &genai.FunctionCall{ID: "c1", Name: "get_case_context", Args: map[string]any{"caseId": case1}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "c2", Name: "get_evidence_status", Args: map[string]any{"caseId": case1}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "c3", Name: "evaluate_warranty", Args: map[string]any{"caseId": case1}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "c4", Name: "search_inventory", Args: map[string]any{"caseId": case1, "componentId": intCompLegID, "quantity": 1, "includeAlternatives": false}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "c5", Name: "record_agent_event", Args: map[string]any{"eventType": "REPLANNING_STARTED", "summary": "Preferred warehouse out of stock; searching alternatives"}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "c6", Name: "search_inventory", Args: map[string]any{"caseId": case1, "componentId": intCompLegID, "quantity": 1, "includeAlternatives": true}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "c7", Name: "record_agent_event", Args: map[string]any{"eventType": "REPLANNING_COMPLETED", "summary": "Alternative warehouse WH-JKT-02 can fulfill 1 unit"}}},
		// Test unlisted tool injection blocked cleanly
		scriptedStep{fnCall: &genai.FunctionCall{ID: "c8", Name: "approve_proposal_directly", Args: map[string]any{"proposalId": "bad"}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "c9", Name: "submit_resolution_proposal", Args: map[string]any{
			"proposalType":    "SHIP_REPLACEMENT_COMPONENT",
			"summary":         "Ship 1 LEG-001 from WH-JKT-02 to resolve missing part",
			"rationale":       "Preferred WH-JKT-01 has zero stock; alternative WH-JKT-02 has 5 available and warranty is ELIGIBLE.",
			"supportingFacts": []any{map[string]any{"key": "warehouseStock", "value": 5, "source": "search_inventory"}},
			"evidenceIds":     []any{},
			"action":          map[string]any{"type": "SHIP_REPLACEMENT_COMPONENT", "componentId": intCompLegID, "quantity": 1, "sourceWarehouseId": intWH2ID},
		}}},
		scriptedStep{text: "Proposal submitted for Supervisor approval."},
	)

	llm.setScript(run2,
		scriptedStep{fnCall: &genai.FunctionCall{ID: "d1", Name: "get_case_context", Args: map[string]any{"caseId": case2}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "d2", Name: "get_evidence_status", Args: map[string]any{"caseId": case2}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "d3", Name: "evaluate_warranty", Args: map[string]any{"caseId": case2}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "d4", Name: "search_service_slots", Args: map[string]any{"caseId": case2}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "d5", Name: "submit_resolution_proposal", Args: map[string]any{
			"proposalType":    "SCHEDULE_TECHNICIAN",
			"summary":         "Schedule furniture technician for damaged CHAIR-GAS-LIFT",
			"rationale":       "DAMAGE_PHOTO verified, warranty ELIGIBLE, component requires technician, open slot confirmed.",
			"supportingFacts": []any{map[string]any{"key": "requiresTechnician", "value": true, "source": "get_case_context"}},
			"evidenceIds":     []any{intEvidenceID},
			"action":          map[string]any{"type": "SCHEDULE_TECHNICIAN", "serviceSlotId": intSlot1ID},
		}}},
		scriptedStep{text: "Technician proposal submitted."},
	)

	application, err := app.New(
		context.Background(),
		testConfig(mc.server.URL, config.ExecutionModeAsync),
		app.WithModelFactory(func(_ context.Context, _ config.Config) (adkmodel.LLM, error) { return llm, nil }),
	)
	require.NoError(t, err)

	// Dispatch both concurrently
	assert.False(t, application.Orchestrator.DispatchAsync(run1, case1))
	assert.True(t, application.Orchestrator.DispatchAsync(run1, case1)) // duplicate ignored
	assert.False(t, application.Orchestrator.DispatchAsync(run2, case2))

	waitCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, application.Shutdown(waitCtx))

	mc.mu.Lock()
	defer mc.mu.Unlock()
	require.Len(t, mc.proposals[run1], 1)
	assert.Equal(t, schemas.ProposalTypeShipReplacementComponent, mc.proposals[run1][0].ProposalType)
	require.Len(t, mc.proposals[run2], 1)
	assert.Equal(t, schemas.ProposalTypeScheduleTechnician, mc.proposals[run2][0].ProposalType)
	assert.Equal(t, []string{intEvidenceID}, mc.proposals[run2][0].EvidenceIDs)

	// Verify Gap G2: orchestrator did NOT overwrite COMPLETED with another status
	require.Len(t, mc.runStatuses[run1], 1)
	assert.Equal(t, schemas.AgentRunStatusRunning, mc.runStatuses[run1][0].Status)
	require.Len(t, mc.runStatuses[run2], 1)
	assert.Equal(t, schemas.AgentRunStatusRunning, mc.runStatuses[run2][0].Status)

	// Verify every emitted event contains the right runId and unlisted tool produced TOOL_CALL_FAILED
	var foundReplanStart, foundUnlistedFail bool
	for _, ev := range mc.events[run1] {
		assert.Equal(t, run1, ev.Details["runId"])
		if ev.EventType == schemas.AgentEventReplanningStarted {
			foundReplanStart = true
		}
		if ev.EventType == schemas.AgentEventToolCallFailed && ev.ToolName != nil && *ev.ToolName == "approve_proposal_directly" {
			foundUnlistedFail = true
		}
	}
	assert.True(t, foundReplanStart)
	assert.True(t, foundUnlistedFail)
	for _, ev := range mc.events[run2] {
		assert.Equal(t, run2, ev.Details["runId"])
	}

	snap := application.Metrics.Snapshot()
	assert.Equal(t, int64(2), snap.CompletedTotal)
	assert.Equal(t, int64(1), snap.DuplicateSkippedTotal)
	assert.Equal(t, int64(1), snap.ReplanningTotal)
}

func TestIntegrationEvidenceGateAndIterationLimit(t *testing.T) {
	mc := newMockCore(t)
	hingeID := intCompHingeID

	caseEv := "33333333-3333-4333-8333-000000000001"
	runEv := "44444444-4444-4444-8444-000000000001"
	mc.cases[caseEv] = schemas.CaseContext{
		Case: schemas.CaseContextCase{ID: caseEv, CaseNumber: "CASE-EV", CaseType: schemas.CaseTypeDamagedComponent, Description: "Broken hinge", Status: schemas.CaseStatusInvestigating, ComponentID: &hingeID, AffectedQuantity: 1},
		Order: schemas.CaseContextOrder{ID: intOrderID, OrderNumber: "ORD-DEMO-001", ServiceAreaCode: "JKT-SOUTH"},
		OrderItem: schemas.CaseContextOrderItem{
			ID: intOrderItemID, Quantity: 1,
			Product:    schemas.ProductRef{ID: intProductID, SKU: "TABLE-001", Name: "Meja Modular A", Category: "TABLE"},
			Components: []schemas.ComponentRef{{ID: intCompHingeID, SKU: "HINGE-002", Name: "Engsel pintu", QuantityPerProduct: 2, RequiresTechnician: false}},
		},
		Evidence: []schemas.EvidenceMetadata{},
	}
	mc.evidenceSatisfied[caseEv] = false

	caseLoop := "33333333-3333-4333-8333-000000000002"
	runLoop := "44444444-4444-4444-8444-000000000002"
	mc.cases[caseLoop] = mc.cases[caseEv]

	llm := newFakeLLM()
	llm.setScript(runEv,
		scriptedStep{fnCall: &genai.FunctionCall{ID: "e1", Name: "get_case_context", Args: map[string]any{"caseId": caseEv}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "e2", Name: "get_evidence_status", Args: map[string]any{"caseId": caseEv}}},
		scriptedStep{fnCall: &genai.FunctionCall{ID: "e3", Name: "request_additional_evidence", Args: map[string]any{"requestType": "DAMAGE_PHOTO", "messageForCustomerService": "Please upload a clear photo of the damaged hinge."}}},
		scriptedStep{text: "Requested DAMAGE_PHOTO."},
	)
	loopSteps := make([]scriptedStep, 10)
	for i := range loopSteps {
		loopSteps[i] = scriptedStep{fnCall: &genai.FunctionCall{ID: fmt.Sprintf("l%d", i), Name: "get_case_context", Args: map[string]any{"caseId": caseLoop}}}
	}
	llm.setScript(runLoop, loopSteps...)

	cfg := testConfig(mc.server.URL, config.ExecutionModeSync)
	cfg.AgentMaxIterations = 3
	cfg.AgentMaxToolCalls = 6

	application, err := app.New(
		context.Background(),
		cfg,
		app.WithModelFactory(func(_ context.Context, _ config.Config) (adkmodel.LLM, error) { return llm, nil }),
	)
	require.NoError(t, err)

	_, statusEv := application.Orchestrator.DispatchSync(context.Background(), runEv, caseEv)
	assert.Equal(t, schemas.AgentRunStatusNeedsInput, statusEv)
	mc.mu.Lock()
	assert.Len(t, mc.evidenceRequests[caseEv], 1)
	assert.Empty(t, mc.proposals[runEv])
	mc.mu.Unlock()

	_, statusLoop := application.Orchestrator.DispatchSync(context.Background(), runLoop, caseLoop)
	assert.Equal(t, schemas.AgentRunStatusNeedsManualReview, statusLoop)
}

func TestIntegrationGracefulShutdownCancelsStalledRun(t *testing.T) {
	mc := newMockCore(t)
	caseID := "55555555-5555-4555-8555-000000000001"
	runID := "66666666-6666-4666-8666-000000000001"
	llm := &blockingLLM{started: make(chan struct{})}

	rootCtx, cancel := context.WithCancel(context.Background())
	cfg := testConfig(mc.server.URL, config.ExecutionModeAsync)
	application, err := app.New(
		rootCtx,
		cfg,
		app.WithModelFactory(func(_ context.Context, _ config.Config) (adkmodel.LLM, error) { return llm, nil }),
	)
	require.NoError(t, err)

	assert.False(t, application.Orchestrator.DispatchAsync(runID, caseID))
	select {
	case <-llm.started:
	case <-time.After(3 * time.Second):
		t.Fatal("run never reached model")
	}

	cancel()
	waitCtx, wCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer wCancel()
	require.NoError(t, application.Shutdown(waitCtx))

	mc.mu.Lock()
	defer mc.mu.Unlock()
	require.GreaterOrEqual(t, len(mc.runStatuses[runID]), 2)
	last := mc.runStatuses[runID][len(mc.runStatuses[runID])-1]
	assert.Equal(t, schemas.AgentRunStatusFailed, last.Status)
	require.NotNil(t, last.FailureCode)
	assert.Equal(t, "RUN_CANCELLED", *last.FailureCode)
}

type blockingLLM struct {
	started chan struct{}
	once    sync.Once
}

func (b *blockingLLM) Name() string { return "blocking-llm" }

func (b *blockingLLM) GenerateContent(ctx context.Context, _ *adkmodel.LLMRequest, _ bool) iter.Seq2[*adkmodel.LLMResponse, error] {
	return func(yield func(*adkmodel.LLMResponse, error) bool) {
		b.once.Do(func() { close(b.started) })
		<-ctx.Done()
		yield(nil, ctx.Err())
	}
}
