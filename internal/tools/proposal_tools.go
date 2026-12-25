package tools

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	adkagent "google.golang.org/adk/agent"
	adktool "google.golang.org/adk/tool"
	"google.golang.org/adk/tool/functiontool"

	"solvio-agent/internal/schemas"
)

const maxCorrectiveProposalPasses = 1

// SubmitProposalArgs holds the raw proposal payload submitted by the model.
// Using json.RawMessage for Action and SupportingFact.Value preserves exact JSON
// types, duplicate-key detection, and unknown-field rejection during validation.
type SubmitProposalArgs struct {
	ProposalType         string                   `json:"proposalType"`
	Summary              string                   `json:"summary"`
	Rationale            string                   `json:"rationale"`
	SupportingFacts      []SupportingFactToolArgs `json:"supportingFacts"`
	EvidenceIDs          []string                 `json:"evidenceIds"`
	Action               json.RawMessage          `json:"action"`
	CustomerMessageDraft *string                  `json:"customerMessageDraft,omitempty"`
}

// SupportingFactToolArgs represents one structured supporting fact from the model.
type SupportingFactToolArgs struct {
	Key    string          `json:"key"`
	Value  json.RawMessage `json:"value"`
	Source string          `json:"source"`
}

// SubmitProposalResult returns the persisted proposal summary to the model.
type SubmitProposalResult struct {
	ProposalID   string `json:"proposalId"`
	ProposalType string `json:"proposalType"`
	Status       string `json:"status"`
	Duplicate    bool   `json:"duplicate"`
	Message      string `json:"message"`
}

func submitProposalInputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Required: []string{
			"proposalType",
			"summary",
			"rationale",
			"supportingFacts",
			"evidenceIds",
			"action",
		},
		Properties: map[string]*jsonschema.Schema{
			"proposalType": {
				Type:        "string",
				Description: "Exact resolution type: SHIP_REPLACEMENT_COMPONENT or SCHEDULE_TECHNICIAN.",
				Enum:        []any{"SHIP_REPLACEMENT_COMPONENT", "SCHEDULE_TECHNICIAN"},
			},
			"summary": {
				Type:        "string",
				Description: "Concise 10-300 char action summary referencing component/warehouse or technician slot.",
				MinLength:   ptrInt(10),
				MaxLength:   ptrInt(300),
			},
			"rationale": {
				Type:        "string",
				Description: "Factual 10-1000 char justification grounded strictly in tool results (no chain-of-thought).",
				MinLength:   ptrInt(10),
				MaxLength:   ptrInt(1000),
			},
			"supportingFacts": {
				Type:        "array",
				Description: "At least 1 structured fact citing tool evidence.",
				MinItems:    ptrInt(1),
				Items: &jsonschema.Schema{
					Type:     "object",
					Required: []string{"key", "value", "source"},
					Properties: map[string]*jsonschema.Schema{
						"key":    {Type: "string", MinLength: ptrInt(1), MaxLength: ptrInt(100)},
						"value":  {Description: "Non-null JSON value (string, number, boolean, array, or object)."},
						"source": {Type: "string", MinLength: ptrInt(1), MaxLength: ptrInt(100)},
					},
				},
			},
			"evidenceIds": {
				Type:        "array",
				Description: "Deterministic array of evidence UUIDs belonging to this case (use [] if none).",
				Items:       &jsonschema.Schema{Type: "string"},
			},
			"action": {
				Type:        "object",
				Description: "Discriminated action payload matching proposalType. For SHIP_REPLACEMENT_COMPONENT: {type, componentId, quantity, sourceWarehouseId}. For SCHEDULE_TECHNICIAN: {type, serviceSlotId}. No extra fields.",
				Required:    []string{"type"},
				Properties: map[string]*jsonschema.Schema{
					"type": {
						Type: "string",
						Enum: []any{"SHIP_REPLACEMENT_COMPONENT", "SCHEDULE_TECHNICIAN"},
					},
					"componentId":       {Type: "string", Description: "Required for SHIP_REPLACEMENT_COMPONENT: BOM component UUID."},
					"quantity":          {Type: "integer", Description: "Required for SHIP_REPLACEMENT_COMPONENT: integer quantity (1..affectedQuantity)."},
					"sourceWarehouseId": {Type: "string", Description: "Required for SHIP_REPLACEMENT_COMPONENT: fulfillable warehouse UUID."},
					"serviceSlotId":     {Type: "string", Description: "Required for SCHEDULE_TECHNICIAN: available technician slot UUID."},
				},
			},
			"customerMessageDraft": {
				Type:        "string",
				Description: "Optional non-promissory customer message draft (max 2000 chars); notes approval is still pending.",
				MaxLength:   ptrInt(2000),
			},
		},
	}
}

func ptrInt(v int) *int { return &v }

func (r *Registry) newSubmitResolutionProposalTool() (adktool.Tool, error) {
	return functiontool.New(functiontool.Config{
		Name:        ToolSubmitResolutionProposal,
		Description: "Validate and submit the single final ResolutionProposal for Supervisor approval. Never sets requiresApproval or executes stock/booking actions. Core transitions the run to COMPLETED and case to AWAITING_APPROVAL on acceptance; stop immediately after success without calling update_agent_run_status.",
		InputSchema: submitProposalInputSchema(),
	}, func(ctx adkagent.ToolContext, args SubmitProposalArgs) (SubmitProposalResult, error) {
		st, err := r.resolveState(ctx)
		if err != nil {
			return SubmitProposalResult{}, err
		}
		return withToolLock(st, func() (SubmitProposalResult, error) {
			if st.IsProposalSubmitted() {
				return SubmitProposalResult{}, fmt.Errorf("PROPOSAL_ALREADY_SUBMITTED: a proposal has already been submitted for this run; stop calling tools")
			}
			if st.IsEvidenceRequested() {
				return SubmitProposalResult{}, fmt.Errorf("RUN_ALREADY_TERMINAL: additional evidence was already requested for this run; do not submit a proposal")
			}

			proposal, err := r.buildProposal(args)
			if err != nil {
				return SubmitProposalResult{}, r.handleProposalReject(ctx, st, err)
			}

			// 1. Strict schema, discriminator, exact-key, UUID, and affectedQuantity validation.
			if err := schemas.ValidateResolutionProposal(r.validator, proposal, st.GetAffectedQuantity()); err != nil {
				return SubmitProposalResult{}, r.handleProposalReject(ctx, st, err)
			}

			// 2. Authoritative RunState domain policy checks grounded in tool outputs.
			if err := r.validateProposalAgainstRunState(st, proposal); err != nil {
				return SubmitProposalResult{}, r.handleProposalReject(ctx, st, err)
			}

			r.emitToolStarted(ctx, st, ToolSubmitResolutionProposal)
			res, err := r.client.SubmitProposal(ctx, st.GetRunID(), proposal)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolSubmitResolutionProposal, err, map[string]any{
					"proposalType": proposal.ProposalType,
				})
				r.maybeRecordFatalCoreError(st, ToolSubmitResolutionProposal, err)
				return SubmitProposalResult{}, fmt.Errorf("%s", formatToolError(err, r.redactor))
			}

			// Mark terminal state immediately once Core accepted the proposal so no
			// subsequent telemetry error or model timeout can overwrite COMPLETED.
			st.MarkProposalSubmitted(res.ID)
			st.RecordBusinessResult(fmt.Sprintf("Submitted proposal %s (%s)", res.ID, res.ProposalType))

			r.emitToolSucceeded(ctx, st, ToolSubmitResolutionProposal,
				fmt.Sprintf("Submitted %s proposal awaiting Supervisor approval", res.ProposalType),
				map[string]any{
					"proposalId":   res.ID,
					"proposalType": res.ProposalType,
					"status":       res.Status,
					"duplicate":    res.IsDuplicate(),
				},
			)
			name := ToolSubmitResolutionProposal
			r.emitEvent(ctx, st, schemas.AgentEventProposalCreated, &name,
				fmt.Sprintf("Proposal created (%s): %s", res.ProposalType, proposal.Summary),
				map[string]any{
					"proposalId":   res.ID,
					"proposalType": res.ProposalType,
					"status":       res.Status,
					"duplicate":    res.IsDuplicate(),
				},
			)

			return SubmitProposalResult{
				ProposalID:   res.ID,
				ProposalType: string(res.ProposalType),
				Status:       string(res.Status),
				Duplicate:    res.IsDuplicate(),
				Message:      "Proposal accepted by Core Backend; run is now COMPLETED and awaiting Supervisor approval. Stop calling tools and give a concise closing summary.",
			}, nil
		})
	})
}

func (r *Registry) buildProposal(args SubmitProposalArgs) (schemas.ResolutionProposal, error) {
	facts := make([]schemas.SupportingFact, 0, len(args.SupportingFacts))
	for _, f := range args.SupportingFacts {
		valRaw, err := marshalRawJSON(f.Value)
		if err != nil {
			return schemas.ResolutionProposal{}, fmt.Errorf("supportingFact %q has invalid value: %w", f.Key, err)
		}
		facts = append(facts, schemas.SupportingFact{
			Key:    strings.TrimSpace(f.Key),
			Value:  valRaw,
			Source: strings.TrimSpace(f.Source),
		})
	}

	evidenceIDs := make([]string, 0, len(args.EvidenceIDs))
	for _, id := range args.EvidenceIDs {
		evidenceIDs = append(evidenceIDs, strings.TrimSpace(id))
	}

	var draft *string
	if args.CustomerMessageDraft != nil {
		cleaned := strings.TrimSpace(r.redactor.RedactString(*args.CustomerMessageDraft))
		if utf8.RuneCountInString(cleaned) > 0 {
			draft = &cleaned
		}
	}

	actionRaw, err := marshalRawJSON(args.Action)
	if err != nil {
		return schemas.ResolutionProposal{}, fmt.Errorf("action must be a valid JSON object: %w", err)
	}

	return schemas.ResolutionProposal{
		ProposalType:         schemas.ProposalType(strings.TrimSpace(args.ProposalType)),
		Summary:              strings.TrimSpace(r.redactor.RedactString(args.Summary)),
		Rationale:            strings.TrimSpace(r.redactor.RedactString(args.Rationale)),
		SupportingFacts:      facts,
		EvidenceIDs:          evidenceIDs,
		Action:               actionRaw,
		CustomerMessageDraft: draft,
	}, nil
}

func (r *Registry) validateProposalAgainstRunState(st RunState, proposal schemas.ResolutionProposal) error {
	if evChecked, evSatisfied := st.GetEvidenceStatus(); evChecked && !evSatisfied && st.GetCaseType() == schemas.CaseTypeDamagedComponent {
		return fmt.Errorf("EVIDENCE_REQUIRED: DAMAGED_COMPONENT lacks required DAMAGE_PHOTO; call request_additional_evidence instead")
	}

	if wChecked, wResult := st.GetWarranty(); wChecked && wResult != schemas.WarrantyResultEligible {
		return fmt.Errorf("WARRANTY_INELIGIBLE: warranty result is %s; escalate via update_agent_run_status(NEEDS_MANUAL_REVIEW)", wResult)
	}

	if st.HasCaseContext() {
		for i, id := range proposal.EvidenceIDs {
			if !st.HasEvidenceID(id) {
				return fmt.Errorf("INVALID_EVIDENCE_REF: evidenceIds[%d] (%s) does not belong to the active case", i, id)
			}
		}
	}

	switch proposal.ProposalType {
	case schemas.ProposalTypeShipReplacementComponent:
		var act schemas.ReplacementAction
		if err := json.Unmarshal(proposal.Action, &act); err != nil {
			return fmt.Errorf("invalid replacement action: %w", err)
		}
		if st.HasCaseContext() {
			comp, inBOM := st.IsComponentInBOM(act.ComponentID)
			if !inBOM {
				return fmt.Errorf("INVALID_COMPONENT: componentId %s is not in the active order item's BOM", act.ComponentID)
			}
			if pinned := st.GetCaseComponentID(); pinned != nil && *pinned != act.ComponentID {
				return fmt.Errorf("INVALID_COMPONENT: componentId %s does not match case.componentId %s", act.ComponentID, *pinned)
			}
			if st.GetCaseType() == schemas.CaseTypeDamagedComponent && comp.RequiresTechnician {
				return fmt.Errorf("COMPONENT_REQUIRES_TECHNICIAN: DAMAGED_COMPONENT %s requires a technician; call search_service_slots and propose SCHEDULE_TECHNICIAN instead", comp.SKU)
			}
		}
		if st.HasInventorySearch() {
			cand, ok := st.GetFulfillableWarehouse(act.ComponentID, act.SourceWarehouseID)
			if !ok {
				return fmt.Errorf("INSUFFICIENT_STOCK: warehouse %s was not verified as fulfillable for component %s; call search_inventory first or escalate to NEEDS_MANUAL_REVIEW", act.SourceWarehouseID, act.ComponentID)
			}
			if cand.QuantityAvailable < act.Quantity {
				return fmt.Errorf("INSUFFICIENT_STOCK: warehouse %s only has %d available, requested %d", act.SourceWarehouseID, cand.QuantityAvailable, act.Quantity)
			}
		}

	case schemas.ProposalTypeScheduleTechnician:
		var act schemas.TechnicianAction
		if err := json.Unmarshal(proposal.Action, &act); err != nil {
			return fmt.Errorf("invalid technician action: %w", err)
		}
		if st.HasServiceSlotSearch() {
			slot, ok := st.GetAvailableSlot(act.ServiceSlotID)
			if !ok || slot.AvailableCapacity <= 0 {
				return fmt.Errorf("SLOT_UNAVAILABLE: serviceSlotId %s was not verified with availableCapacity > 0; call search_service_slots first or escalate to NEEDS_MANUAL_REVIEW", act.ServiceSlotID)
			}
		}
	}

	return nil
}

func (r *Registry) handleProposalReject(ctx adkagent.ToolContext, st RunState, validationErr error) error {
	attempt, allowed := st.ConsumeCorrectiveAttempt()
	r.emitToolFailed(ctx, st, ToolSubmitResolutionProposal, validationErr, map[string]any{
		"validationRejected": true,
		"correctiveAttempt":  attempt,
		"retryAllowed":       allowed,
	})
	if allowed {
		return fmt.Errorf("INVALID_PROPOSAL (corrective attempt %d of %d used): %s. Fix this exact issue and resubmit submit_resolution_proposal at most once.", attempt, maxCorrectiveProposalPasses, validationErr.Error())
	}
	return fmt.Errorf("INVALID_PROPOSAL_EXHAUSTED: %s. Maximum corrective retry already used; do NOT call submit_resolution_proposal again. Call update_agent_run_status with NEEDS_MANUAL_REVIEW or FAILED.", validationErr.Error())
}
