package schemas

// UserRole matches solvio-v1.yaml UserRole enum.
type UserRole string

const (
	UserRoleCustomerService UserRole = "CUSTOMER_SERVICE"
	UserRoleSupervisor      UserRole = "SUPERVISOR"
)

func (r UserRole) IsValid() bool {
	switch r {
	case UserRoleCustomerService, UserRoleSupervisor:
		return true
	default:
		return false
	}
}

// CaseType matches AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type CaseType string

const (
	CaseTypeMissingComponent CaseType = "MISSING_COMPONENT"
	CaseTypeDamagedComponent CaseType = "DAMAGED_COMPONENT"
)

func (t CaseType) IsValid() bool {
	switch t {
	case CaseTypeMissingComponent, CaseTypeDamagedComponent:
		return true
	default:
		return false
	}
}

// CaseStatus matches AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type CaseStatus string

const (
	CaseStatusOpen               CaseStatus = "OPEN"
	CaseStatusInvestigating      CaseStatus = "INVESTIGATING"
	CaseStatusWaitingForEvidence CaseStatus = "WAITING_FOR_EVIDENCE"
	CaseStatusAwaitingApproval   CaseStatus = "AWAITING_APPROVAL"
	CaseStatusNeedsManualReview  CaseStatus = "NEEDS_MANUAL_REVIEW"
	CaseStatusActionInProgress   CaseStatus = "ACTION_IN_PROGRESS"
	CaseStatusResolved           CaseStatus = "RESOLVED"
	CaseStatusClosed             CaseStatus = "CLOSED"
)

func (s CaseStatus) IsValid() bool {
	switch s {
	case CaseStatusOpen,
		CaseStatusInvestigating,
		CaseStatusWaitingForEvidence,
		CaseStatusAwaitingApproval,
		CaseStatusNeedsManualReview,
		CaseStatusActionInProgress,
		CaseStatusResolved,
		CaseStatusClosed:
		return true
	default:
		return false
	}
}

// AgentRunStatus matches AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type AgentRunStatus string

const (
	AgentRunStatusQueued            AgentRunStatus = "QUEUED"
	AgentRunStatusRunning           AgentRunStatus = "RUNNING"
	AgentRunStatusCompleted         AgentRunStatus = "COMPLETED"
	AgentRunStatusNeedsInput        AgentRunStatus = "NEEDS_INPUT"
	AgentRunStatusNeedsManualReview AgentRunStatus = "NEEDS_MANUAL_REVIEW"
	AgentRunStatusFailed            AgentRunStatus = "FAILED"
	AgentRunStatusCancelled         AgentRunStatus = "CANCELLED"
)

func (s AgentRunStatus) IsValid() bool {
	switch s {
	case AgentRunStatusQueued,
		AgentRunStatusRunning,
		AgentRunStatusCompleted,
		AgentRunStatusNeedsInput,
		AgentRunStatusNeedsManualReview,
		AgentRunStatusFailed,
		AgentRunStatusCancelled:
		return true
	default:
		return false
	}
}

// IsAgentAllowedRunStatus reports whether the AI Agent Service is allowed to
// send status s in PATCH /internal/v1/agent-runs/{runId}/status.
// QUEUED and CANCELLED are exclusively controlled by Core Backend.
func IsAgentAllowedRunStatus(s AgentRunStatus) bool {
	switch s {
	case AgentRunStatusRunning,
		AgentRunStatusCompleted,
		AgentRunStatusNeedsInput,
		AgentRunStatusNeedsManualReview,
		AgentRunStatusFailed:
		return true
	default:
		return false
	}
}

// ProposalType matches AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type ProposalType string

const (
	ProposalTypeShipReplacementComponent ProposalType = "SHIP_REPLACEMENT_COMPONENT"
	ProposalTypeScheduleTechnician       ProposalType = "SCHEDULE_TECHNICIAN"
)

func (t ProposalType) IsValid() bool {
	switch t {
	case ProposalTypeShipReplacementComponent, ProposalTypeScheduleTechnician:
		return true
	default:
		return false
	}
}

// ProposalStatus matches AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type ProposalStatus string

const (
	ProposalStatusPendingApproval ProposalStatus = "PENDING_APPROVAL"
	ProposalStatusApproved        ProposalStatus = "APPROVED"
	ProposalStatusRejected        ProposalStatus = "REJECTED"
	ProposalStatusStale           ProposalStatus = "STALE"
	ProposalStatusExecuted        ProposalStatus = "EXECUTED"
)

func (s ProposalStatus) IsValid() bool {
	switch s {
	case ProposalStatusPendingApproval,
		ProposalStatusApproved,
		ProposalStatusRejected,
		ProposalStatusStale,
		ProposalStatusExecuted:
		return true
	default:
		return false
	}
}

// WarrantyResult matches AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type WarrantyResult string

const (
	WarrantyResultEligible       WarrantyResult = "ELIGIBLE"
	WarrantyResultIneligible     WarrantyResult = "INELIGIBLE"
	WarrantyResultReviewRequired WarrantyResult = "REVIEW_REQUIRED"
)

func (r WarrantyResult) IsValid() bool {
	switch r {
	case WarrantyResultEligible, WarrantyResultIneligible, WarrantyResultReviewRequired:
		return true
	default:
		return false
	}
}

// EvidenceType matches AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type EvidenceType string

const (
	EvidenceTypeDamagePhoto    EvidenceType = "DAMAGE_PHOTO"
	EvidenceTypeComponentPhoto EvidenceType = "COMPONENT_PHOTO"
	EvidenceTypeOrderLabel     EvidenceType = "ORDER_LABEL"
	EvidenceTypeOther          EvidenceType = "OTHER"
)

func (t EvidenceType) IsValid() bool {
	switch t {
	case EvidenceTypeDamagePhoto,
		EvidenceTypeComponentPhoto,
		EvidenceTypeOrderLabel,
		EvidenceTypeOther:
		return true
	default:
		return false
	}
}

// ReplacementRequestStatus matches AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type ReplacementRequestStatus string

const (
	ReplacementRequestStatusRequested  ReplacementRequestStatus = "REQUESTED"
	ReplacementRequestStatusFulfilling ReplacementRequestStatus = "FULFILLING"
	ReplacementRequestStatusShipped    ReplacementRequestStatus = "SHIPPED"
	ReplacementRequestStatusDelivered  ReplacementRequestStatus = "DELIVERED"
	ReplacementRequestStatusCancelled  ReplacementRequestStatus = "CANCELLED"
)

func (s ReplacementRequestStatus) IsValid() bool {
	switch s {
	case ReplacementRequestStatusRequested,
		ReplacementRequestStatusFulfilling,
		ReplacementRequestStatusShipped,
		ReplacementRequestStatusDelivered,
		ReplacementRequestStatusCancelled:
		return true
	default:
		return false
	}
}

// ServiceBookingStatus matches AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type ServiceBookingStatus string

const (
	ServiceBookingStatusBooked    ServiceBookingStatus = "BOOKED"
	ServiceBookingStatusCancelled ServiceBookingStatus = "CANCELLED"
	ServiceBookingStatusCompleted ServiceBookingStatus = "COMPLETED"
)

func (s ServiceBookingStatus) IsValid() bool {
	switch s {
	case ServiceBookingStatusBooked,
		ServiceBookingStatusCancelled,
		ServiceBookingStatusCompleted:
		return true
	default:
		return false
	}
}

// ActionType matches AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type ActionType string

const (
	ActionTypeShipReplacementComponent ActionType = "SHIP_REPLACEMENT_COMPONENT"
	ActionTypeScheduleTechnician       ActionType = "SCHEDULE_TECHNICIAN"
)

func (t ActionType) IsValid() bool {
	switch t {
	case ActionTypeShipReplacementComponent, ActionTypeScheduleTechnician:
		return true
	default:
		return false
	}
}

// ActionStatus matches AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type ActionStatus string

const (
	ActionStatusCreated    ActionStatus = "CREATED"
	ActionStatusInProgress ActionStatus = "IN_PROGRESS"
	ActionStatusCompleted  ActionStatus = "COMPLETED"
	ActionStatusFailed     ActionStatus = "FAILED"
	ActionStatusCancelled  ActionStatus = "CANCELLED"
)

func (s ActionStatus) IsValid() bool {
	switch s {
	case ActionStatusCreated,
		ActionStatusInProgress,
		ActionStatusCompleted,
		ActionStatusFailed,
		ActionStatusCancelled:
		return true
	default:
		return false
	}
}

// AgentEventType matches all 11 event types in AI-AGENT-TECH-SPEC.md §15 and solvio-v1.yaml.
type AgentEventType string

const (
	AgentEventRunStarted          AgentEventType = "RUN_STARTED"
	AgentEventToolCallStarted     AgentEventType = "TOOL_CALL_STARTED"
	AgentEventToolCallSucceeded   AgentEventType = "TOOL_CALL_SUCCEEDED"
	AgentEventToolCallFailed      AgentEventType = "TOOL_CALL_FAILED"
	AgentEventFactIdentified      AgentEventType = "FACT_IDENTIFIED"
	AgentEventReplanningStarted   AgentEventType = "REPLANNING_STARTED"
	AgentEventReplanningCompleted AgentEventType = "REPLANNING_COMPLETED"
	AgentEventEvidenceRequested   AgentEventType = "EVIDENCE_REQUESTED"
	AgentEventProposalCreated     AgentEventType = "PROPOSAL_CREATED"
	AgentEventRunStatusChanged    AgentEventType = "RUN_STATUS_CHANGED"
	AgentEventAgentNote           AgentEventType = "AGENT_NOTE"
)

func (t AgentEventType) IsValid() bool {
	switch t {
	case AgentEventRunStarted,
		AgentEventToolCallStarted,
		AgentEventToolCallSucceeded,
		AgentEventToolCallFailed,
		AgentEventFactIdentified,
		AgentEventReplanningStarted,
		AgentEventReplanningCompleted,
		AgentEventEvidenceRequested,
		AgentEventProposalCreated,
		AgentEventRunStatusChanged,
		AgentEventAgentNote:
		return true
	default:
		return false
	}
}

// ErrorCode enumerates all 29 error codes from solvio-v1.yaml:1052-1080 and
// SolvioAI-Backend src/common/errors/error-codes.ts verbatim.
type ErrorCode string

const (
	ErrCodeValidationError        ErrorCode = "VALIDATION_ERROR"
	ErrCodeUnauthenticated        ErrorCode = "UNAUTHENTICATED"
	ErrCodeTokenExpired           ErrorCode = "TOKEN_EXPIRED"
	ErrCodeForbiddenRole          ErrorCode = "FORBIDDEN_ROLE"
	ErrCodeNotFound               ErrorCode = "NOT_FOUND"
	ErrCodeConflict               ErrorCode = "CONFLICT"
	ErrCodeCaseInvalidState       ErrorCode = "CASE_INVALID_STATE"
	ErrCodeActiveRunExists        ErrorCode = "ACTIVE_RUN_EXISTS"
	ErrCodeProposalStale          ErrorCode = "PROPOSAL_STALE"
	ErrCodeProposalAlreadyDecided ErrorCode = "PROPOSAL_ALREADY_DECIDED"
	ErrCodeDuplicateApproval      ErrorCode = "DUPLICATE_APPROVAL"
	ErrCodeInsufficientStock      ErrorCode = "INSUFFICIENT_STOCK"
	ErrCodeSlotUnavailable        ErrorCode = "SLOT_UNAVAILABLE"
	ErrCodeActionInvalidState     ErrorCode = "ACTION_INVALID_STATE"
	ErrCodeUploadTooLarge         ErrorCode = "UPLOAD_TOO_LARGE"
	ErrCodeUnsupportedMedia       ErrorCode = "UNSUPPORTED_MEDIA"
	ErrCodeRateLimited            ErrorCode = "RATE_LIMITED"
	ErrCodeAgentDispatchFailed    ErrorCode = "AGENT_DISPATCH_FAILED"
	ErrCodeInternalError          ErrorCode = "INTERNAL_ERROR"
	ErrCodeInvalidServiceKey      ErrorCode = "INVALID_SERVICE_KEY"
	ErrCodeCaseNotInvestigating   ErrorCode = "CASE_NOT_INVESTIGATING"
	ErrCodeRunNotRunning          ErrorCode = "RUN_NOT_RUNNING"
	ErrCodeProposalAlreadyExists  ErrorCode = "PROPOSAL_ALREADY_EXISTS"
	ErrCodeInvalidStateTransition ErrorCode = "INVALID_STATE_TRANSITION"
	ErrCodeInvalidComponent       ErrorCode = "INVALID_COMPONENT"
	ErrCodeWarrantyIneligible     ErrorCode = "WARRANTY_INELIGIBLE"
	ErrCodeEvidenceRequired       ErrorCode = "EVIDENCE_REQUIRED"
	ErrCodeInvalidEvidenceRef     ErrorCode = "INVALID_EVIDENCE_REF"
	ErrCodeEventIDConflict        ErrorCode = "EVENT_ID_CONFLICT"
)

func (c ErrorCode) IsValid() bool {
	switch c {
	case ErrCodeValidationError,
		ErrCodeUnauthenticated,
		ErrCodeTokenExpired,
		ErrCodeForbiddenRole,
		ErrCodeNotFound,
		ErrCodeConflict,
		ErrCodeCaseInvalidState,
		ErrCodeActiveRunExists,
		ErrCodeProposalStale,
		ErrCodeProposalAlreadyDecided,
		ErrCodeDuplicateApproval,
		ErrCodeInsufficientStock,
		ErrCodeSlotUnavailable,
		ErrCodeActionInvalidState,
		ErrCodeUploadTooLarge,
		ErrCodeUnsupportedMedia,
		ErrCodeRateLimited,
		ErrCodeAgentDispatchFailed,
		ErrCodeInternalError,
		ErrCodeInvalidServiceKey,
		ErrCodeCaseNotInvestigating,
		ErrCodeRunNotRunning,
		ErrCodeProposalAlreadyExists,
		ErrCodeInvalidStateTransition,
		ErrCodeInvalidComponent,
		ErrCodeWarrantyIneligible,
		ErrCodeEvidenceRequired,
		ErrCodeInvalidEvidenceRef,
		ErrCodeEventIDConflict:
		return true
	default:
		return false
	}
}

// ErrorDetail preserves arbitrary OpenAPI Error.details entries (e.g. both
// {"field": "caseId", "message": "..."} and {"message": "..."}).
type ErrorDetail map[string]any

// ErrorBody matches components/schemas/Error in solvio-v1.yaml.
type ErrorBody struct {
	Code      ErrorCode     `json:"code"`
	Message   string        `json:"message"`
	Details   []ErrorDetail `json:"details,omitempty"`
	RequestID string        `json:"requestId"`
}

// ErrorEnvelope matches components/schemas/ErrorResponse in solvio-v1.yaml.
type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}
