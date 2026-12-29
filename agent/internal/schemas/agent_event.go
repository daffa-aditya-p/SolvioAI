package schemas

import "time"

// AgentEventCreate matches components/schemas/AgentEventCreate.
// Note: Details uses omitempty; live Core Backend canonicalJson treats {} and
// null as distinct values during idempotent retry conflict checks.
type AgentEventCreate struct {
	EventID   string         `json:"eventId" validate:"required,uuid"`
	EventType AgentEventType `json:"eventType" validate:"required,oneof=RUN_STARTED TOOL_CALL_STARTED TOOL_CALL_SUCCEEDED TOOL_CALL_FAILED FACT_IDENTIFIED REPLANNING_STARTED REPLANNING_COMPLETED EVIDENCE_REQUESTED PROPOSAL_CREATED RUN_STATUS_CHANGED AGENT_NOTE"`
	ToolName  *string        `json:"toolName,omitempty" validate:"omitempty,max=120"`
	Summary   string         `json:"summary" validate:"required,min=3,max=500"`
	Details   map[string]any `json:"details,omitempty"`
}

// AgentEvent matches components/schemas/AgentEvent.
type AgentEvent struct {
	ID         string         `json:"id"`
	AgentRunID string         `json:"agentRunId"`
	EventID    string         `json:"eventId"`
	SequenceNo int            `json:"sequenceNo"`
	EventType  AgentEventType `json:"eventType"`
	ToolName   *string        `json:"toolName,omitempty"`
	Summary    string         `json:"summary"`
	Details    map[string]any `json:"details,omitempty"`
	CreatedAt  time.Time      `json:"createdAt"`
}
