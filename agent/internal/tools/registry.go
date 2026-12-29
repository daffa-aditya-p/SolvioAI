package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	adkagent "google.golang.org/adk/agent"
	adktool "google.golang.org/adk/tool"

	"solvio-agent/internal/coreapi"
	"solvio-agent/internal/schemas"
)

// Exact 9 allowlisted tool names per AI-AGENT-TECH-SPEC.md §8 and §10.2.
const (
	ToolGetCaseContext            = "get_case_context"
	ToolGetEvidenceStatus         = "get_evidence_status"
	ToolEvaluateWarranty          = "evaluate_warranty"
	ToolSearchInventory           = "search_inventory"
	ToolSearchServiceSlots        = "search_service_slots"
	ToolRequestAdditionalEvidence = "request_additional_evidence"
	ToolRecordAgentEvent          = "record_agent_event"
	ToolSubmitResolutionProposal  = "submit_resolution_proposal"
	ToolUpdateAgentRunStatus      = "update_agent_run_status"
)

var allowedToolOrder = []string{
	ToolGetCaseContext,
	ToolGetEvidenceStatus,
	ToolEvaluateWarranty,
	ToolSearchInventory,
	ToolSearchServiceSlots,
	ToolRequestAdditionalEvidence,
	ToolRecordAgentEvent,
	ToolSubmitResolutionProposal,
	ToolUpdateAgentRunStatus,
}

var allowedToolSet = map[string]bool{
	ToolGetCaseContext:            true,
	ToolGetEvidenceStatus:         true,
	ToolEvaluateWarranty:          true,
	ToolSearchInventory:           true,
	ToolSearchServiceSlots:        true,
	ToolRequestAdditionalEvidence: true,
	ToolRecordAgentEvent:          true,
	ToolSubmitResolutionProposal:  true,
	ToolUpdateAgentRunStatus:      true,
}

// ToolMeta describes one allowlisted tool for the read-only ops console (/api/meta).
type ToolMeta struct {
	Name        string `json:"name"`
	Category    string `json:"category"`
	Endpoint    string `json:"endpoint"`
	Description string `json:"description"`
	MutatesRun  bool   `json:"mutatesRun"`
}

// ToolCatalog returns a static, secret-free metadata snapshot of all 9 tools.
func ToolCatalog() []ToolMeta {
	return []ToolMeta{
		{Name: ToolGetCaseContext, Category: "read", Endpoint: "GET /internal/v1/agent-tools/cases/{caseId}/context", Description: "Fetch PII-free case, order, BOM, and evidence metadata."},
		{Name: ToolGetEvidenceStatus, Category: "read", Endpoint: "GET /internal/v1/agent-tools/cases/{caseId}/evidence-status", Description: "Verify required evidence gate status for the case type."},
		{Name: ToolEvaluateWarranty, Category: "read", Endpoint: "POST /internal/v1/agent-tools/warranty/evaluate", Description: "Evaluate authoritative warranty eligibility via Core Backend."},
		{Name: ToolSearchInventory, Category: "read", Endpoint: "POST /internal/v1/agent-tools/inventory/search", Description: "Search preferred or alternative warehouse stock (filters canFulfill=true)."},
		{Name: ToolSearchServiceSlots, Category: "read", Endpoint: "POST /internal/v1/agent-tools/service-slots/search", Description: "Search available technician slots (default [now, now+45d] UTC)."},
		{Name: ToolRequestAdditionalEvidence, Category: "action", Endpoint: "POST /internal/v1/agent-tools/cases/{caseId}/evidence-requests", Description: "Request missing evidence from CS and transition run to NEEDS_INPUT.", MutatesRun: true},
		{Name: ToolRecordAgentEvent, Category: "callback", Endpoint: "POST /internal/v1/agent-runs/{runId}/events", Description: "Record sanitized semantic timeline facts and replanning milestones."},
		{Name: ToolSubmitResolutionProposal, Category: "callback", Endpoint: "POST /internal/v1/agent-runs/{runId}/proposals", Description: "Validate and submit one structured resolution proposal (max 1 corrective pass).", MutatesRun: true},
		{Name: ToolUpdateAgentRunStatus, Category: "callback", Endpoint: "PATCH /internal/v1/agent-runs/{runId}/status", Description: "Escalate run to NEEDS_MANUAL_REVIEW or FAILED when no proposal is safe.", MutatesRun: true},
	}
}

// AllowedToolNames returns a sorted copy of the exact 9 allowlisted tool names.
func AllowedToolNames() []string {
	out := make([]string, len(allowedToolOrder))
	copy(out, allowedToolOrder)
	sort.Strings(out)
	return out
}

// IsAllowedTool reports whether name is one of the exact 9 allowlisted tools.
func IsAllowedTool(name string) bool {
	return allowedToolSet[strings.TrimSpace(name)]
}

// RunState exposes per-run concurrency, cached facts, and ownership guards to
// tool handlers without importing internal/agent.
type RunState interface {
	GetRunID() string
	GetCaseID() string
	ToolLock() *sync.Mutex

	RecordCaseContext(ctx *schemas.CaseContext)
	HasCaseContext() bool
	GetCaseType() schemas.CaseType
	GetCaseComponentID() *string
	GetAffectedQuantity() int
	GetOrderServiceArea() string
	IsComponentInBOM(componentID string) (schemas.ComponentRef, bool)
	HasEvidenceID(evidenceID string) bool

	RecordEvidenceStatus(resp *schemas.EvidenceStatusResponse)
	GetEvidenceStatus() (checked bool, satisfied bool)

	RecordWarranty(resp *schemas.WarrantyEvaluateResponse)
	GetWarranty() (checked bool, result schemas.WarrantyResult)

	RecordInventorySearch(req schemas.InventorySearchRequest, resp *schemas.InventorySearchResponse, fulfillable []schemas.InventoryCandidate)
	HasInventorySearch() bool
	GetFulfillableWarehouse(componentID, warehouseID string) (schemas.InventoryCandidate, bool)

	RecordServiceSlots(resp *schemas.ServiceSlotSearchResponse, available []schemas.ServiceSlotCandidate)
	HasServiceSlotSearch() bool
	GetAvailableSlot(slotID string) (schemas.ServiceSlotCandidate, bool)

	IncrementReplanning()
	RecordBusinessResult(note string)

	ConsumeCorrectiveAttempt() (attempt int, allowed bool)
	MarkProposalSubmitted(proposalID string)
	IsProposalSubmitted() bool
	MarkEvidenceRequested(reqType schemas.EvidenceType)
	IsEvidenceRequested() bool
	MarkTerminalStatus(status schemas.AgentRunStatus, failureCode, failureMessage string)
	HasTerminalOutcome() bool
	GetTerminalStatus() schemas.AgentRunStatus
	RecordFatalError(status schemas.AgentRunStatus, code, message string)
}

// StateLookup resolves the RunState associated with an ADK sessionID.
type StateLookup func(sessionID string) (RunState, bool)

// Option customizes Registry construction.
type Option func(*Registry)

// WithLogger configures structured logging for tool diagnostics.
func WithLogger(logger *slog.Logger) Option {
	return func(r *Registry) {
		if logger != nil {
			r.logger = logger
		}
	}
}

// WithRedactor configures secret/PII redaction for emitted events and messages.
func WithRedactor(redactor *coreapi.Redactor) Option {
	return func(r *Registry) {
		if redactor != nil {
			r.redactor = redactor
		}
	}
}

// WithClock overrides time.Now for deterministic slot search window defaults.
func WithClock(now func() time.Time) Option {
	return func(r *Registry) {
		if now != nil {
			r.now = now
		}
	}
}

// WithOnToolCall hooks a callback incremented on every tool invocation (for metrics).
func WithOnToolCall(fn func(toolName string, succeeded bool)) Option {
	return func(r *Registry) {
		r.onToolCall = fn
	}
}

// WithOnReplan hooks a callback incremented whenever REPLANNING_STARTED is recorded.
func WithOnReplan(fn func()) Option {
	return func(r *Registry) {
		r.onReplan = fn
	}
}

// Registry constructs and owns the exact 9 allowlisted ADK function tools.
type Registry struct {
	client      coreapi.Client
	lookupState StateLookup
	validator   *validator.Validate
	logger      *slog.Logger
	redactor    *coreapi.Redactor
	now         func() time.Time
	onToolCall  func(toolName string, succeeded bool)
	onReplan    func()
	adkTools    []adktool.Tool
}

// NewRegistry builds all 9 allowlisted ADK function tools bound to client and lookupState.
func NewRegistry(client coreapi.Client, lookupState StateLookup, opts ...Option) (*Registry, error) {
	if client == nil {
		return nil, fmt.Errorf("coreapi client must not be nil")
	}
	if lookupState == nil {
		return nil, fmt.Errorf("state lookup must not be nil")
	}

	r := &Registry{
		client:      client,
		lookupState: lookupState,
		validator:   schemas.NewValidator(),
		logger:      slog.Default(),
		redactor:    coreapi.NewRedactor(),
		now:         func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}

	builders := []func() (adktool.Tool, error){
		r.newGetCaseContextTool,
		r.newGetEvidenceStatusTool,
		r.newEvaluateWarrantyTool,
		r.newSearchInventoryTool,
		r.newSearchServiceSlotsTool,
		r.newRequestAdditionalEvidenceTool,
		r.newRecordAgentEventTool,
		r.newSubmitResolutionProposalTool,
		r.newUpdateAgentRunStatusTool,
	}

	built := make([]adktool.Tool, 0, len(builders))
	for _, build := range builders {
		t, err := build()
		if err != nil {
			return nil, err
		}
		if !IsAllowedTool(t.Name()) {
			return nil, fmt.Errorf("refusing to register unlisted tool %q", t.Name())
		}
		built = append(built, t)
	}
	if len(built) != len(allowedToolOrder) {
		return nil, fmt.Errorf("expected exactly %d tools, built %d", len(allowedToolOrder), len(built))
	}
	r.adkTools = built
	return r, nil
}

// ADKTools returns a slice copy of all 9 registered ADK tools.
func (r *Registry) ADKTools() []adktool.Tool {
	out := make([]adktool.Tool, len(r.adkTools))
	copy(out, r.adkTools)
	return out
}

func (r *Registry) resolveState(ctx adkagent.ToolContext) (RunState, error) {
	if ctx == nil {
		return nil, fmt.Errorf("missing tool context")
	}
	st, ok := r.lookupState(ctx.SessionID())
	if !ok || st == nil {
		return nil, fmt.Errorf("no active run state for session")
	}
	return st, nil
}

func (r *Registry) verifyCaseBinding(st RunState, requestedCaseID string) (string, error) {
	trimmed := strings.TrimSpace(requestedCaseID)
	if trimmed == "" {
		return st.GetCaseID(), nil
	}
	if !schemas.IsCanonicalUUID(trimmed) {
		return "", fmt.Errorf("VALIDATION_ERROR: caseId must be a canonical 36-char UUID")
	}
	if trimmed != st.GetCaseID() {
		return "", fmt.Errorf("CROSS_CASE_ACCESS_DENIED: caseId does not match the active run's case")
	}
	return trimmed, nil
}

func (r *Registry) recordCallMetric(toolName string, succeeded bool) {
	if r.onToolCall != nil {
		r.onToolCall(toolName, succeeded)
	}
}

// emitEvent posts a sanitized telemetry event to Core Backend on a best-effort
// basis so transient observability blips never mask an already-committed action.
func (r *Registry) emitEvent(ctx context.Context, st RunState, eventType schemas.AgentEventType, toolName *string, summary string, details map[string]any) {
	enriched := make(map[string]any, len(details)+1)
	for k, v := range details {
		enriched[k] = v
	}
	enriched["runId"] = st.GetRunID()

	safeSummary := r.redactor.SanitizeLogSummary(summary)
	if utf8.RuneCountInString(safeSummary) < 3 {
		safeSummary = string(eventType)
	}

	ev := schemas.AgentEventCreate{
		EventID:   uuid.NewString(),
		EventType: eventType,
		ToolName:  toolName,
		Summary:   safeSummary,
		Details:   r.redactor.RedactDetails(enriched),
	}

	emitCtx := ctx
	if emitCtx.Err() != nil {
		var cancel context.CancelFunc
		emitCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
	}

	if _, err := r.client.RecordAgentEvent(emitCtx, st.GetRunID(), ev); err != nil {
		r.logger.Warn("failed to record agent telemetry event",
			"runId", st.GetRunID(),
			"eventType", string(eventType),
			"error", r.redactor.RedactString(err.Error()),
		)
	}
}

// emitToolStarted sends TOOL_CALL_STARTED before executing a tool.
func (r *Registry) emitToolStarted(ctx context.Context, st RunState, toolName string) {
	name := toolName
	r.emitEvent(ctx, st, schemas.AgentEventToolCallStarted, &name, fmt.Sprintf("Starting tool %s", toolName), map[string]any{
		"toolName": toolName,
	})
}

// emitToolSucceeded sends TOOL_CALL_SUCCEEDED after a tool succeeds.
func (r *Registry) emitToolSucceeded(ctx context.Context, st RunState, toolName, summary string, details map[string]any) {
	r.recordCallMetric(toolName, true)
	name := toolName
	r.emitEvent(ctx, st, schemas.AgentEventToolCallSucceeded, &name, summary, details)
}

// emitToolFailed sends TOOL_CALL_FAILED after a tool fails and classifies typed errors cleanly.
func (r *Registry) emitToolFailed(ctx context.Context, st RunState, toolName string, err error, extra map[string]any) {
	r.recordCallMetric(toolName, false)
	name := toolName
	code := errorCodeOf(err)
	details := map[string]any{
		"toolName":  toolName,
		"errorCode": code,
	}
	for k, v := range extra {
		details[k] = v
	}
	summary := fmt.Sprintf("Tool call failed: %s (%s)", toolName, code)
	r.emitEvent(ctx, st, schemas.AgentEventToolCallFailed, &name, summary, details)
}

func errorCodeOf(err error) string {
	if err == nil {
		return "UNKNOWN"
	}
	var te *coreapi.TransientError
	if errors.As(err, &te) {
		if te.StatusCode == 429 {
			return string(schemas.ErrCodeRateLimited)
		}
		if te.StatusCode >= 500 {
			return string(schemas.ErrCodeInternalError)
		}
		return "TRANSIENT_ERROR"
	}
	var be *coreapi.BusinessRejectError
	if errors.As(err, &be) && be.Code != "" {
		return be.Code
	}
	var se *coreapi.StateConflictError
	if errors.As(err, &se) && se.Code != "" {
		return se.Code
	}
	var ce *coreapi.ContractError
	if errors.As(err, &ce) && ce.Code != "" {
		return ce.Code
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "RUN_TIMEOUT"
	}
	if errors.Is(err, context.Canceled) {
		return "RUN_CANCELLED"
	}
	return "TOOL_ERROR"
}

func formatToolError(err error, r *coreapi.Redactor) string {
	code := errorCodeOf(err)
	var te *coreapi.TransientError
	if errors.As(err, &te) {
		return fmt.Sprintf("TECHNICAL_ERROR [%s]: Core API transient failure (%s). Do NOT interpret this as zero stock, missing warranty, or unavailable slots.", code, r.RedactString(te.Error()))
	}
	var be *coreapi.BusinessRejectError
	if errors.As(err, &be) {
		return fmt.Sprintf("BUSINESS_REJECT [%s]: %s", be.Code, r.RedactString(be.Message))
	}
	var se *coreapi.StateConflictError
	if errors.As(err, &se) {
		return fmt.Sprintf("STATE_CONFLICT [%s]: %s", se.Code, r.RedactString(se.Message))
	}
	var ce *coreapi.ContractError
	if errors.As(err, &ce) {
		return fmt.Sprintf("CONTRACT_ERROR [%s]: %s", ce.Code, r.RedactString(ce.Message))
	}
	return r.RedactString(err.Error())
}

// maybeRecordFatalCoreError marks fatal non-retryable or exhausted-retry Core API
// errors on RunState so BeforeModel aborts immediately instead of falling back
// to INCOMPLETE_INVESTIGATION / NEEDS_MANUAL_REVIEW.
func (r *Registry) maybeRecordFatalCoreError(st RunState, toolName string, err error) {
	if st == nil || err == nil || st.HasTerminalOutcome() {
		return
	}
	var te *coreapi.TransientError
	if errors.As(err, &te) {
		code := errorCodeOf(te)
		st.RecordFatalError(schemas.AgentRunStatusFailed, code, r.redactor.RedactString(fmt.Sprintf("%s failed after transient retries: %s", toolName, te.Error())))
		return
	}
	var ce *coreapi.ContractError
	if errors.As(err, &ce) {
		st.RecordFatalError(schemas.AgentRunStatusFailed, firstNonEmpty(ce.Code, "CONTRACT_ERROR"), r.redactor.RedactString(ce.Message))
		return
	}
	var se *coreapi.StateConflictError
	if errors.As(err, &se) {
		if se.Code == string(schemas.ErrCodeCaseNotInvestigating) {
			st.RecordFatalError(schemas.AgentRunStatusNeedsManualReview, se.Code, r.redactor.RedactString(se.Message))
			return
		}
		st.RecordFatalError(schemas.AgentRunStatusFailed, firstNonEmpty(se.Code, "CONFLICT"), r.redactor.RedactString(se.Message))
		return
	}
	var be *coreapi.BusinessRejectError
	if errors.As(err, &be) && be.Code == string(schemas.ErrCodeNotFound) {
		st.RecordFatalError(schemas.AgentRunStatusFailed, be.Code, r.redactor.RedactString(be.Message))
		return
	}
}

// withToolLock serializes execution of a tool per run (AI-AGENT-TECH-SPEC.md §7.2).
func withToolLock[T any](st RunState, fn func() (T, error)) (T, error) {
	mu := st.ToolLock()
	mu.Lock()
	defer mu.Unlock()
	return fn()
}

func marshalRawJSON(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, fmt.Errorf("value must not be nil")
	}
	if raw, ok := v.(json.RawMessage); ok {
		return raw, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}
