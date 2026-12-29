package tools

import (
	"fmt"
	"strings"
	"unicode/utf8"

	adkagent "google.golang.org/adk/agent"
	adktool "google.golang.org/adk/tool"
	"google.golang.org/adk/tool/functiontool"

	"solvio-agent/internal/schemas"
)

// GetEvidenceStatusArgs holds input arguments for get_evidence_status.
type GetEvidenceStatusArgs struct {
	CaseID string `json:"caseId" jsonschema:"Canonical UUID of the active case."`
}

// RequestAdditionalEvidenceArgs holds input arguments for request_additional_evidence.
type RequestAdditionalEvidenceArgs struct {
	CaseID                    string `json:"caseId,omitempty" jsonschema:"Canonical UUID of the active case (optional; defaults to active run case)."`
	RequestType               string `json:"requestType" jsonschema:"Required evidence type enum: DAMAGE_PHOTO, COMPONENT_PHOTO, ORDER_LABEL, or OTHER."`
	MessageForCustomerService string `json:"messageForCustomerService" jsonschema:"Clear 5-500 character instruction for Customer Service explaining what evidence is needed (no PII or secrets)."`
}

func (r *Registry) newGetEvidenceStatusTool() (adktool.Tool, error) {
	return functiontool.New(functiontool.Config{
		Name:        ToolGetEvidenceStatus,
		Description: "Check whether required evidence (such as DAMAGE_PHOTO for DAMAGED_COMPONENT) has been uploaded for the active case.",
	}, func(ctx adkagent.ToolContext, args GetEvidenceStatusArgs) (schemas.EvidenceStatusResponse, error) {
		st, err := r.resolveState(ctx)
		if err != nil {
			return schemas.EvidenceStatusResponse{}, err
		}
		return withToolLock(st, func() (schemas.EvidenceStatusResponse, error) {
			caseID, err := r.verifyCaseBinding(st, args.CaseID)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolGetEvidenceStatus, err, map[string]any{"reason": "case_binding_failed"})
				return schemas.EvidenceStatusResponse{}, err
			}

			r.emitToolStarted(ctx, st, ToolGetEvidenceStatus)
			resp, err := r.client.GetEvidenceStatus(ctx, caseID)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolGetEvidenceStatus, err, nil)
				r.maybeRecordFatalCoreError(st, ToolGetEvidenceStatus, err)
				return schemas.EvidenceStatusResponse{}, fmt.Errorf("%s", formatToolError(err, r.redactor))
			}

			st.RecordEvidenceStatus(resp)
			summary := fmt.Sprintf("Evidence check satisfied for %s", resp.CaseType)
			if !resp.Satisfied {
				summary = fmt.Sprintf("Additional evidence required for %s (missing: %s)", resp.CaseType, joinEvidenceTypes(resp.MissingEvidence))
			}
			r.emitToolSucceeded(ctx, st, ToolGetEvidenceStatus, summary, map[string]any{
				"caseType":          resp.CaseType,
				"satisfied":         resp.Satisfied,
				"requiredEvidence":  resp.RequiredEvidence,
				"availableEvidence": resp.AvailableEvidence,
				"missingEvidence":   resp.MissingEvidence,
			})
			return *resp, nil
		})
	})
}

func (r *Registry) newRequestAdditionalEvidenceTool() (adktool.Tool, error) {
	return functiontool.New(functiontool.Config{
		Name:        ToolRequestAdditionalEvidence,
		Description: "Request missing evidence from Customer Service when required evidence is missing (e.g. DAMAGE_PHOTO for DAMAGED_COMPONENT). Transitions case to WAITING_FOR_EVIDENCE and run to NEEDS_INPUT. Stop immediately after calling this tool; do not submit a proposal or call update_agent_run_status.",
	}, func(ctx adkagent.ToolContext, args RequestAdditionalEvidenceArgs) (schemas.EvidenceRequestResponse, error) {
		st, err := r.resolveState(ctx)
		if err != nil {
			return schemas.EvidenceRequestResponse{}, err
		}
		return withToolLock(st, func() (schemas.EvidenceRequestResponse, error) {
			if st.IsEvidenceRequested() || st.IsProposalSubmitted() {
				return schemas.EvidenceRequestResponse{}, fmt.Errorf("RUN_ALREADY_TERMINAL: terminal outcome already recorded for this run")
			}

			caseID, err := r.verifyCaseBinding(st, args.CaseID)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolRequestAdditionalEvidence, err, map[string]any{"reason": "case_binding_failed"})
				return schemas.EvidenceRequestResponse{}, err
			}

			reqType := schemas.EvidenceType(strings.TrimSpace(args.RequestType))
			if !reqType.IsValid() {
				err := fmt.Errorf("VALIDATION_ERROR: unsupported requestType %q (allowed: DAMAGE_PHOTO, COMPONENT_PHOTO, ORDER_LABEL, OTHER)", args.RequestType)
				r.emitToolFailed(ctx, st, ToolRequestAdditionalEvidence, err, nil)
				return schemas.EvidenceRequestResponse{}, err
			}

			cleanMsg := strings.TrimSpace(r.redactor.RedactString(args.MessageForCustomerService))
			msgLen := utf8.RuneCountInString(cleanMsg)
			if msgLen < 5 || msgLen > 500 {
				err := fmt.Errorf("VALIDATION_ERROR: messageForCustomerService must be between 5 and 500 characters (got %d)", msgLen)
				r.emitToolFailed(ctx, st, ToolRequestAdditionalEvidence, err, nil)
				return schemas.EvidenceRequestResponse{}, err
			}

			r.emitToolStarted(ctx, st, ToolRequestAdditionalEvidence)
			resp, err := r.client.RequestAdditionalEvidence(ctx, caseID, schemas.EvidenceRequestCreate{
				RequestType:               reqType,
				MessageForCustomerService: cleanMsg,
			})
			if err != nil {
				r.emitToolFailed(ctx, st, ToolRequestAdditionalEvidence, err, nil)
				r.maybeRecordFatalCoreError(st, ToolRequestAdditionalEvidence, err)
				return schemas.EvidenceRequestResponse{}, fmt.Errorf("%s", formatToolError(err, r.redactor))
			}

			// Core already transitioned AgentRun -> NEEDS_INPUT and Case -> WAITING_FOR_EVIDENCE.
			st.MarkEvidenceRequested(reqType)
			st.RecordBusinessResult(fmt.Sprintf("Requested %s; run finished NEEDS_INPUT", reqType))

			r.emitToolSucceeded(ctx, st, ToolRequestAdditionalEvidence,
				fmt.Sprintf("Additional evidence requested (%s); case awaiting upload", reqType),
				map[string]any{
					"requestType": reqType,
					"caseStatus":  resp.CaseStatus,
					"recorded":    resp.Recorded,
				},
			)
			name := ToolRequestAdditionalEvidence
			r.emitEvent(ctx, st, schemas.AgentEventEvidenceRequested, &name,
				fmt.Sprintf("Requesting additional evidence (%s) from Customer Service", reqType),
				map[string]any{
					"requestType": reqType,
					"caseStatus":  resp.CaseStatus,
				},
			)
			return *resp, nil
		})
	})
}

func joinEvidenceTypes(types []schemas.EvidenceType) string {
	if len(types) == 0 {
		return "none"
	}
	parts := make([]string, len(types))
	for i, t := range types {
		parts[i] = string(t)
	}
	return strings.Join(parts, ", ")
}
