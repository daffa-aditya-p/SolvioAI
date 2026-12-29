package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	adkagent "google.golang.org/adk/agent"
	adkmodel "google.golang.org/adk/model"
	adktool "google.golang.org/adk/tool"
	"google.golang.org/genai"

	"solvio-agent/internal/coreapi"
	"solvio-agent/internal/schemas"
	"solvio-agent/internal/tools"
)

var (
	// ErrIterationLimit is returned when a run exceeds AGENT_MAX_ITERATIONS model turns
	// or AGENT_MAX_TOOL_CALLS tool invocations. Orchestrator maps it to NEEDS_MANUAL_REVIEW.
	ErrIterationLimit = errors.New("agent iteration limit exceeded")
	// ErrToolCallLimit identifies a tool-call-budget breach (wrapped with ErrIterationLimit semantics).
	ErrToolCallLimit = errors.New("agent tool call limit exceeded")
)

// RunState holds isolated per-run in-memory state, concurrency locks, and
// authoritative tool facts (AI-AGENT-TECH-SPEC.md §7.3 + Gaps G1/G2).
type RunState struct {
	RunID     string
	CaseID    string
	SessionID string
	StartedAt time.Time

	// ToolExecutionMu serializes tool handler execution per run (even if ADK
	// schedules parallel goroutines for multi-tool model responses).
	ToolExecutionMu sync.Mutex
	StateMu         sync.Mutex

	hasCaseContext     bool
	caseType           schemas.CaseType
	caseStatus         schemas.CaseStatus
	caseComponentID    *string
	affectedQuantity   int
	orderServiceArea   string
	bomComponents      map[string]schemas.ComponentRef
	evidenceIDs        map[string]schemas.EvidenceMetadata
	evidenceChecked    bool
	evidenceSatisfied  bool
	warrantyChecked    bool
	warrantyResult     schemas.WarrantyResult
	selectedCompID     string
	inventoryHistory   []schemas.InventorySearchResponse
	fulfillableByKey   map[string]schemas.InventoryCandidate
	searchedAnyInv     bool
	slotHistory        []schemas.ServiceSlotSearchResponse
	availableSlots     map[string]schemas.ServiceSlotCandidate
	searchedAnySlot    bool
	currentPlan        string
	replanningCount    int
	businessResults    []string
	modelTurns         int
	toolCalls          int
	correctiveAttempts int
	proposalSubmitted  bool
	proposalID         string
	evidenceRequested  bool
	requestedEvType    schemas.EvidenceType
	terminalStatus     schemas.AgentRunStatus
	failureCode        string
	failureMessage     string
	fatalStatus        schemas.AgentRunStatus
	fatalCode          string
	fatalMessage       string
	abortErr           error
}

var _ tools.RunState = (*RunState)(nil)

// NewRunState initializes isolated state for one dispatched run.
func NewRunState(runID, caseID string, startedAt time.Time) *RunState {
	return &RunState{
		RunID:            runID,
		CaseID:           caseID,
		SessionID:        runID,
		StartedAt:        startedAt.UTC(),
		bomComponents:    make(map[string]schemas.ComponentRef),
		evidenceIDs:      make(map[string]schemas.EvidenceMetadata),
		fulfillableByKey: make(map[string]schemas.InventoryCandidate),
		availableSlots:   make(map[string]schemas.ServiceSlotCandidate),
	}
}

func (s *RunState) GetRunID() string     { return s.RunID }
func (s *RunState) GetCaseID() string    { return s.CaseID }
func (s *RunState) ToolLock() *sync.Mutex { return &s.ToolExecutionMu }

func (s *RunState) RecordCaseContext(ctx *schemas.CaseContext) {
	if ctx == nil {
		return
	}
	s.StateMu.Lock()
	defer s.StateMu.Unlock()

	s.hasCaseContext = true
	s.caseType = ctx.Case.CaseType
	s.caseStatus = ctx.Case.Status
	if ctx.Case.ComponentID != nil {
		cp := *ctx.Case.ComponentID
		s.caseComponentID = &cp
		s.selectedCompID = cp
	} else {
		s.caseComponentID = nil
	}
	s.affectedQuantity = ctx.Case.AffectedQuantity
	s.orderServiceArea = ctx.Order.ServiceAreaCode

	s.bomComponents = make(map[string]schemas.ComponentRef, len(ctx.OrderItem.Components))
	for _, c := range ctx.OrderItem.Components {
		s.bomComponents[c.ID] = c
	}
	s.evidenceIDs = make(map[string]schemas.EvidenceMetadata, len(ctx.Evidence))
	for _, ev := range ctx.Evidence {
		s.evidenceIDs[ev.ID] = ev
	}
}

func (s *RunState) HasCaseContext() bool {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.hasCaseContext
}

func (s *RunState) GetCaseType() schemas.CaseType {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.caseType
}

func (s *RunState) GetCaseComponentID() *string {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	if s.caseComponentID == nil {
		return nil
	}
	cp := *s.caseComponentID
	return &cp
}

func (s *RunState) GetAffectedQuantity() int {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.affectedQuantity
}

func (s *RunState) GetOrderServiceArea() string {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.orderServiceArea
}

func (s *RunState) IsComponentInBOM(componentID string) (schemas.ComponentRef, bool) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	c, ok := s.bomComponents[componentID]
	return c, ok
}

func (s *RunState) HasEvidenceID(evidenceID string) bool {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	_, ok := s.evidenceIDs[evidenceID]
	return ok
}

func (s *RunState) RecordEvidenceStatus(resp *schemas.EvidenceStatusResponse) {
	if resp == nil {
		return
	}
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.evidenceChecked = true
	s.evidenceSatisfied = resp.Satisfied
}

func (s *RunState) GetEvidenceStatus() (checked bool, satisfied bool) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.evidenceChecked, s.evidenceSatisfied
}

func (s *RunState) RecordWarranty(resp *schemas.WarrantyEvaluateResponse) {
	if resp == nil {
		return
	}
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.warrantyChecked = true
	s.warrantyResult = resp.Result
}

func (s *RunState) GetWarranty() (checked bool, result schemas.WarrantyResult) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.warrantyChecked, s.warrantyResult
}

func (s *RunState) RecordInventorySearch(req schemas.InventorySearchRequest, resp *schemas.InventorySearchResponse, fulfillable []schemas.InventoryCandidate) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.searchedAnyInv = true
	s.selectedCompID = req.ComponentID
	if resp != nil {
		s.inventoryHistory = append(s.inventoryHistory, *resp)
	}
	for _, cand := range fulfillable {
		s.fulfillableByKey[req.ComponentID+"|"+cand.WarehouseID] = cand
	}
}

func (s *RunState) HasInventorySearch() bool {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.searchedAnyInv
}

func (s *RunState) GetFulfillableWarehouse(componentID, warehouseID string) (schemas.InventoryCandidate, bool) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	cand, ok := s.fulfillableByKey[componentID+"|"+warehouseID]
	return cand, ok
}

func (s *RunState) RecordServiceSlots(resp *schemas.ServiceSlotSearchResponse, available []schemas.ServiceSlotCandidate) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.searchedAnySlot = true
	if resp != nil {
		s.slotHistory = append(s.slotHistory, *resp)
	}
	for _, slot := range available {
		s.availableSlots[slot.ServiceSlotID] = slot
	}
}

func (s *RunState) HasServiceSlotSearch() bool {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.searchedAnySlot
}

func (s *RunState) GetAvailableSlot(slotID string) (schemas.ServiceSlotCandidate, bool) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	slot, ok := s.availableSlots[slotID]
	return slot, ok
}

func (s *RunState) IncrementReplanning() {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.replanningCount++
}

func (s *RunState) RecordBusinessResult(note string) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.businessResults = append(s.businessResults, note)
}

func (s *RunState) ConsumeCorrectiveAttempt() (attempt int, allowed bool) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.correctiveAttempts++
	// Allow exactly 1 corrective retry after the initial rejected attempt.
	return s.correctiveAttempts, s.correctiveAttempts <= 1
}

func (s *RunState) MarkProposalSubmitted(proposalID string) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.proposalSubmitted = true
	s.proposalID = proposalID
	s.terminalStatus = schemas.AgentRunStatusCompleted
}

func (s *RunState) IsProposalSubmitted() bool {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.proposalSubmitted
}

func (s *RunState) MarkEvidenceRequested(reqType schemas.EvidenceType) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.evidenceRequested = true
	s.requestedEvType = reqType
	s.terminalStatus = schemas.AgentRunStatusNeedsInput
}

func (s *RunState) IsEvidenceRequested() bool {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.evidenceRequested
}

func (s *RunState) MarkTerminalStatus(status schemas.AgentRunStatus, failureCode, failureMessage string) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.terminalStatus = status
	s.failureCode = failureCode
	s.failureMessage = failureMessage
}

func (s *RunState) HasTerminalOutcome() bool {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.proposalSubmitted || s.evidenceRequested || s.terminalStatus != ""
}

func (s *RunState) GetTerminalStatus() schemas.AgentRunStatus {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.terminalStatus
}

// RecordFatalError latches the first fatal Core API error so BeforeModel stops
// immediately and Orchestrator finalizes with the exact status and code instead
// of falling back to INCOMPLETE_INVESTIGATION / NEEDS_MANUAL_REVIEW.
func (s *RunState) RecordFatalError(status schemas.AgentRunStatus, code, message string) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	if s.proposalSubmitted || s.evidenceRequested || s.terminalStatus != "" || s.fatalCode != "" {
		return
	}
	s.fatalStatus = status
	s.fatalCode = code
	s.fatalMessage = message
}

// GetFatalError returns any latched fatal Core API error.
func (s *RunState) GetFatalError() (status schemas.AgentRunStatus, code, message string, ok bool) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	if s.fatalCode == "" {
		return "", "", "", false
	}
	return s.fatalStatus, s.fatalCode, s.fatalMessage, true
}

// SnapshotCounters returns current model turn, tool call, and replanning counts.
func (s *RunState) SnapshotCounters() (modelTurns, toolCalls, replanning int) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.modelTurns, s.toolCalls, s.replanningCount
}

func (s *RunState) incModelTurn() int {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.modelTurns++
	return s.modelTurns
}

func (s *RunState) incToolCall() int {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	s.toolCalls++
	return s.toolCalls
}

func (s *RunState) setAbortErr(err error) {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	if s.abortErr == nil {
		s.abortErr = err
	}
}

func (s *RunState) getAbortErr() error {
	s.StateMu.Lock()
	defer s.StateMu.Unlock()
	return s.abortErr
}

// StateRegistry stores active RunState objects keyed by sessionID (= runID).
type StateRegistry struct {
	states sync.Map
}

// NewStateRegistry creates an empty concurrent RunState registry.
func NewStateRegistry() *StateRegistry {
	return &StateRegistry{}
}

// Put registers st under its SessionID.
func (r *StateRegistry) Put(st *RunState) {
	r.states.Store(st.SessionID, st)
}

// Get returns the *RunState registered under sessionID.
func (r *StateRegistry) Get(sessionID string) (*RunState, bool) {
	v, ok := r.states.Load(sessionID)
	if !ok {
		return nil, false
	}
	st, ok := v.(*RunState)
	return st, ok
}

// Lookup satisfies tools.StateLookup.
func (r *StateRegistry) Lookup(sessionID string) (tools.RunState, bool) {
	st, ok := r.Get(sessionID)
	if !ok {
		return nil, false
	}
	return st, true
}

// Delete removes sessionID from the registry after a run completes.
func (r *StateRegistry) Delete(sessionID string) {
	r.states.Delete(sessionID)
}

// IterationGuard enforces separate model-turn and tool-call caps plus tool
// allowlist & cross-case injection defense across ADK callbacks (Gaps G1 & G2).
type IterationGuard struct {
	registry      *StateRegistry
	coreClient    coreapi.Client
	redactor      *coreapi.Redactor
	logger        *slog.Logger
	maxIterations int
	maxToolCalls  int
}

// NewIterationGuard constructs an IterationGuard using separate model turn and tool call budgets.
func NewIterationGuard(registry *StateRegistry, coreClient coreapi.Client, redactor *coreapi.Redactor, logger *slog.Logger, maxIterations, maxToolCalls int) *IterationGuard {
	if redactor == nil {
		redactor = coreapi.NewRedactor()
	}
	if logger == nil {
		logger = slog.Default()
	}
	if maxIterations < 1 {
		maxIterations = 12
	}
	if maxToolCalls < maxIterations {
		maxToolCalls = maxIterations
	}
	return &IterationGuard{
		registry:      registry,
		coreClient:    coreClient,
		redactor:      redactor,
		logger:        logger,
		maxIterations: maxIterations,
		maxToolCalls:  maxToolCalls,
	}
}

// BeforeModel implements llmagent.BeforeModelCallback.
func (g *IterationGuard) BeforeModel(ctx adkagent.CallbackContext, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	st, ok := g.registry.Get(ctx.SessionID())
	if !ok {
		return nil, fmt.Errorf("missing run state for session %s", ctx.SessionID())
	}
	// Short-circuit immediately once a terminal tool outcome is committed so we
	// never waste an extra Gemini call or race against duplicate dispatches.
	if st.HasTerminalOutcome() {
		return syntheticTerminalResponse(st.GetTerminalStatus()), nil
	}
	if _, code, msg, hasFatal := st.GetFatalError(); hasFatal {
		return nil, fmt.Errorf("fatal Core API error [%s]: %s", code, msg)
	}
	if abortErr := st.getAbortErr(); abortErr != nil {
		return nil, abortErr
	}
	turns := st.incModelTurn()
	if turns > g.maxIterations {
		return nil, fmt.Errorf("%w: reached %d model turns", ErrIterationLimit, g.maxIterations)
	}
	return nil, nil
}

// BeforeTool implements llmagent.BeforeToolCallback.
// Because ADK v1.11.0 converts BeforeTool errors into model functionResponse
// payloads instead of aborting runner.Run, tool-call cap breaches also record
// an abort error on RunState so BeforeModel terminates the loop on the next turn.
func (g *IterationGuard) BeforeTool(ctx adkagent.ToolContext, invokedTool adktool.Tool, args map[string]any) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	st, ok := g.registry.Get(ctx.SessionID())
	if !ok {
		return map[string]any{"error": "missing run state", "code": "INTERNAL_ERROR"}, nil
	}

	rawName := ""
	if invokedTool != nil {
		rawName = invokedTool.Name()
	}
	safeName := sanitizeToolName(rawName, g.redactor)

	// 1. Strict 9-tool allowlist check (catches hallucinated/injected tool calls).
	if invokedTool == nil || !tools.IsAllowedTool(rawName) {
		calls := st.incToolCall()
		g.emitGuardFailure(ctx, st, safeName, "TOOL_NOT_ALLOWED", fmt.Sprintf("Tool call failed: unlisted tool %q rejected", safeName))
		if calls > g.maxToolCalls && !st.HasTerminalOutcome() {
			st.setAbortErr(fmt.Errorf("%w: %w: reached %d tool calls", ErrIterationLimit, ErrToolCallLimit, g.maxToolCalls))
		}
		return map[string]any{
			"error": fmt.Sprintf("Tool %q is not in the allowlist. Use only the 9 approved tools.", safeName),
			"code":  "TOOL_NOT_ALLOWED",
		}, nil
	}

	// 2. Reject extra calls once a terminal action/status has been committed.
	if st.HasTerminalOutcome() {
		return map[string]any{
			"error": fmt.Sprintf("Run already reached terminal status %s. Stop calling tools and provide a concise closing summary.", st.GetTerminalStatus()),
			"code":  "RUN_ALREADY_TERMINAL",
		}, nil
	}

	// 3. Separate tool-call budget guard (Gap G1).
	calls := st.incToolCall()
	if calls > g.maxToolCalls {
		st.setAbortErr(fmt.Errorf("%w: %w: reached %d tool calls", ErrIterationLimit, ErrToolCallLimit, g.maxToolCalls))
		return map[string]any{
			"error": fmt.Sprintf("Tool call limit (%d) exceeded. Stop calling tools.", g.maxToolCalls),
			"code":  "ITERATION_LIMIT_EXCEEDED",
		}, nil
	}

	// 4. Anti-cross-case prompt-injection guard on caseId / runId args.
	if rawCaseID, exists := args["caseId"]; exists && rawCaseID != nil {
		if strCaseID, ok := rawCaseID.(string); ok {
			trimmed := strings.TrimSpace(strCaseID)
			if trimmed != "" && trimmed != st.CaseID {
				g.emitGuardFailure(ctx, st, safeName, "CROSS_CASE_ACCESS_DENIED", fmt.Sprintf("Tool call failed: %s blocked cross-case access", safeName))
				return map[string]any{
					"error": "CROSS_CASE_ACCESS_DENIED: caseId does not match the active case.",
					"code":  "CROSS_CASE_ACCESS_DENIED",
				}, nil
			}
		}
	}
	if rawRunID, exists := args["runId"]; exists && rawRunID != nil {
		if strRunID, ok := rawRunID.(string); ok {
			trimmed := strings.TrimSpace(strRunID)
			if trimmed != "" && trimmed != st.RunID {
				g.emitGuardFailure(ctx, st, safeName, "CROSS_RUN_ACCESS_DENIED", fmt.Sprintf("Tool call failed: %s blocked cross-run access", safeName))
				return map[string]any{
					"error": "CROSS_RUN_ACCESS_DENIED: runId does not match the active run.",
					"code":  "CROSS_RUN_ACCESS_DENIED",
				}, nil
			}
		}
	}

	return nil, nil
}

func (g *IterationGuard) emitGuardFailure(ctx context.Context, st *RunState, toolName, reasonCode, summary string) {
	if g.coreClient == nil {
		return
	}
	emitCtx := ctx
	if emitCtx.Err() != nil {
		var cancel context.CancelFunc
		emitCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
	}
	name := toolName
	ev := schemas.AgentEventCreate{
		EventID:   uuid.NewString(),
		EventType: schemas.AgentEventToolCallFailed,
		ToolName:  &name,
		Summary:   g.redactor.SanitizeLogSummary(summary),
		Details: g.redactor.RedactDetails(map[string]any{
			"runId":         st.RunID,
			"errorCode":     reasonCode,
			"attemptedTool": toolName,
		}),
	}
	if _, err := g.coreClient.RecordAgentEvent(emitCtx, st.RunID, ev); err != nil {
		g.logger.Warn("failed to record guard TOOL_CALL_FAILED event",
			"runId", st.RunID,
			"reasonCode", reasonCode,
			"error", g.redactor.RedactString(err.Error()),
		)
	}
}

func sanitizeToolName(name string, r *coreapi.Redactor) string {
	clean := strings.TrimSpace(r.RedactString(name))
	if clean == "" {
		return "unknown_tool"
	}
	if utf8.RuneCountInString(clean) > 120 {
		clean = string([]rune(clean)[:120])
	}
	return clean
}

func syntheticTerminalResponse(status schemas.AgentRunStatus) *adkmodel.LLMResponse {
	text := fmt.Sprintf("Investigation concluded with status %s.", status)
	return &adkmodel.LLMResponse{
		Content: genai.NewContentFromText(text, genai.RoleModel),
	}
}
