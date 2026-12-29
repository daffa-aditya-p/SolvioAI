package schemas

import (
	"encoding/json"
	"time"
)

// SupportingFact captures one evidence-backed fact referenced by a proposal.
// Value is kept as json.RawMessage so string, number, boolean, array, and object
// values round-trip faithfully without coercing everything to string.
type SupportingFact struct {
	Key    string          `json:"key" validate:"required,min=1,max=100"`
	Value  json.RawMessage `json:"value"`
	Source string          `json:"source" validate:"required,min=1,max=100"`
}

// ResolutionProposal matches components/schemas/ProposalSubmitRequest and
// AI-AGENT-TECH-SPEC.md §9. EvidenceIDs intentionally omits omitempty so the
// wire payload always transmits an array ([] rather than omitting or null).
type ResolutionProposal struct {
	ProposalType         ProposalType     `json:"proposalType" validate:"required,oneof=SHIP_REPLACEMENT_COMPONENT SCHEDULE_TECHNICIAN"`
	Summary              string           `json:"summary" validate:"required,min=10,max=300"`
	Rationale            string           `json:"rationale" validate:"required,min=10,max=1000"`
	SupportingFacts      []SupportingFact `json:"supportingFacts" validate:"required,min=1,dive"`
	EvidenceIDs          []string         `json:"evidenceIds" validate:"dive,uuid"`
	Action               json.RawMessage  `json:"action" validate:"required"`
	CustomerMessageDraft *string          `json:"customerMessageDraft,omitempty" validate:"omitempty,max=2000"`
}

// ProposalSubmitRequest aliases ResolutionProposal to match the OpenAPI schema name.
type ProposalSubmitRequest = ResolutionProposal

// ReplacementAction matches components/schemas/ReplacementActionInput.
type ReplacementAction struct {
	Type              ProposalType `json:"type" validate:"required,eq=SHIP_REPLACEMENT_COMPONENT"`
	ComponentID       string       `json:"componentId" validate:"required,uuid"`
	Quantity          int          `json:"quantity" validate:"required,gt=0"`
	SourceWarehouseID string       `json:"sourceWarehouseId" validate:"required,uuid"`
}

// ReplacementActionInput aliases ReplacementAction to match the OpenAPI schema name.
type ReplacementActionInput = ReplacementAction

// TechnicianAction matches components/schemas/TechnicianActionInput.
type TechnicianAction struct {
	Type          ProposalType `json:"type" validate:"required,eq=SCHEDULE_TECHNICIAN"`
	ServiceSlotID string       `json:"serviceSlotId" validate:"required,uuid"`
}

// TechnicianActionInput aliases TechnicianAction to match the OpenAPI schema name.
type TechnicianActionInput = TechnicianAction

// ReplacementActionEnriched matches components/schemas/ReplacementActionEnriched.
type ReplacementActionEnriched struct {
	Type              ProposalType `json:"type"`
	ComponentID       string       `json:"componentId"`
	ComponentName     string       `json:"componentName"`
	Quantity          int          `json:"quantity"`
	SourceWarehouseID string       `json:"sourceWarehouseId"`
	WarehouseName     string       `json:"warehouseName"`
	QuantityAvailable *int         `json:"quantityAvailable,omitempty"`
}

// TechnicianActionEnriched matches components/schemas/TechnicianActionEnriched.
type TechnicianActionEnriched struct {
	Type            ProposalType `json:"type"`
	ServiceSlotID   string       `json:"serviceSlotId"`
	StartsAt        time.Time    `json:"startsAt"`
	EndsAt          time.Time    `json:"endsAt"`
	ServiceAreaCode string       `json:"serviceAreaCode"`
}

// ProposalDetail matches components/schemas/ProposalDetail plus the undocumented
// duplicate flag emitted by live SolvioAI-Backend proposals.service.ts.
// Note: evidenceIds is accepted on submit and persisted by Core, but omitted
// from ProposalDetail responses.
type ProposalDetail struct {
	ID                   string           `json:"id"`
	CaseID               string           `json:"caseId"`
	AgentRunID           string           `json:"agentRunId"`
	ProposalType         ProposalType     `json:"proposalType"`
	Status               ProposalStatus   `json:"status"`
	Summary              string           `json:"summary"`
	Rationale            string           `json:"rationale"`
	SupportingFacts      []map[string]any `json:"supportingFacts"`
	Action               json.RawMessage  `json:"action"`
	CustomerMessageDraft *string          `json:"customerMessageDraft,omitempty"`
	CreatedAt            time.Time        `json:"createdAt"`
	UpdatedAt            *time.Time       `json:"updatedAt,omitempty"`
	Duplicate            *bool            `json:"duplicate,omitempty"`
}

// IsDuplicate reports whether the response represents an idempotent replay.
func (p ProposalDetail) IsDuplicate() bool {
	return p.Duplicate != nil && *p.Duplicate
}
