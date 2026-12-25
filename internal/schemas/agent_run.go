package schemas

import "time"

// AgentDispatchRequest matches components/schemas/AgentDispatchRequest.
type AgentDispatchRequest struct {
	RunID  string `json:"runId" validate:"required,uuid"`
	CaseID string `json:"caseId" validate:"required,uuid"`
}

// AgentDispatchResponse matches components/schemas/AgentDispatchResponse.
// Status is populated only in opt-in AGENT_EXECUTION_MODE=sync mode.
type AgentDispatchResponse struct {
	Accepted       bool           `json:"accepted"`
	RunID          string         `json:"runId"`
	AlreadyRunning bool           `json:"alreadyRunning"`
	Status         AgentRunStatus `json:"status,omitempty"`
}

// AgentRunStatusUpdate matches components/schemas/AgentRunStatusUpdate.
// Only RUNNING, COMPLETED, NEEDS_INPUT, NEEDS_MANUAL_REVIEW, and FAILED are
// valid agent-sent values.
type AgentRunStatusUpdate struct {
	Status         AgentRunStatus `json:"status" validate:"required,oneof=RUNNING COMPLETED NEEDS_INPUT NEEDS_MANUAL_REVIEW FAILED"`
	FailureCode    *string        `json:"failureCode,omitempty" validate:"omitempty,max=100"`
	FailureMessage *string        `json:"failureMessage,omitempty" validate:"omitempty,max=1000"`
}

// AgentRunSummary matches components/schemas/AgentRunSummary.
type AgentRunSummary struct {
	ID             string         `json:"id"`
	CaseID         string         `json:"caseId"`
	Status         AgentRunStatus `json:"status"`
	StartedAt      *time.Time     `json:"startedAt,omitempty"`
	FinishedAt     *time.Time     `json:"finishedAt,omitempty"`
	FailureCode    *string        `json:"failureCode,omitempty"`
	FailureMessage *string        `json:"failureMessage,omitempty"`
	CreatedAt      time.Time      `json:"createdAt"`
}
