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

// UpdateAgentRunStatusArgs holds input arguments for update_agent_run_status.
type UpdateAgentRunStatusArgs struct {
	Status         string  `json:"status" jsonschema:"Allowed terminal escalation status: NEEDS_MANUAL_REVIEW or FAILED."`
	FailureCode    *string `json:"failureCode,omitempty" jsonschema:"Optional concise machine code (max 100 chars), e.g. INSUFFICIENT_STOCK, WARRANTY_INELIGIBLE, INVALID_COMPONENT, SLOT_UNAVAILABLE."`
	FailureMessage *string `json:"failureMessage,omitempty" jsonschema:"Optional concise factual reason (max 1000 chars, no secrets or PII)."`
}

// UpdateAgentRunStatusResult returns the updated run status summary.
type UpdateAgentRunStatusResult struct {
	RunID   string `json:"runId"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

func (r *Registry) newUpdateAgentRunStatusTool() (adktool.Tool, error) {
	return functiontool.New(functiontool.Config{
		Name:        ToolUpdateAgentRunStatus,
		Description: "Escalate the active run to NEEDS_MANUAL_REVIEW or FAILED when no safe proposal can be submitted. Do NOT call this with QUEUED, CANCELLED, RUNNING, COMPLETED (owned by submit_resolution_proposal), or NEEDS_INPUT (owned by request_additional_evidence).",
	}, func(ctx adkagent.ToolContext, args UpdateAgentRunStatusArgs) (UpdateAgentRunStatusResult, error) {
		st, err := r.resolveState(ctx)
		if err != nil {
			return UpdateAgentRunStatusResult{}, err
		}
		return withToolLock(st, func() (UpdateAgentRunStatusResult, error) {
			status := schemas.AgentRunStatus(strings.TrimSpace(args.Status))

			// Enforce Gap G2 strict ownership matrix.
			switch status {
			case schemas.AgentRunStatusNeedsManualReview, schemas.AgentRunStatusFailed:
				if st.IsProposalSubmitted() || st.IsEvidenceRequested() {
					return UpdateAgentRunStatusResult{}, fmt.Errorf("RUN_ALREADY_TERMINAL: run already terminated as %s; do not overwrite status", st.GetTerminalStatus())
				}
			case schemas.AgentRunStatusCompleted:
				if !st.IsProposalSubmitted() {
					return UpdateAgentRunStatusResult{}, fmt.Errorf("VALIDATION_ERROR: COMPLETED requires a submitted proposal via submit_resolution_proposal")
				}
				return UpdateAgentRunStatusResult{
					RunID:   st.GetRunID(),
					Status:  string(schemas.AgentRunStatusCompleted),
					Message: "Run is already COMPLETED after proposal submission.",
				}, nil
			case schemas.AgentRunStatusNeedsInput:
				if !st.IsEvidenceRequested() {
					return UpdateAgentRunStatusResult{}, fmt.Errorf("VALIDATION_ERROR: NEEDS_INPUT requires calling request_additional_evidence")
				}
				return UpdateAgentRunStatusResult{
					RunID:   st.GetRunID(),
					Status:  string(schemas.AgentRunStatusNeedsInput),
					Message: "Run is already NEEDS_INPUT after evidence request.",
				}, nil
			default:
				return UpdateAgentRunStatusResult{}, fmt.Errorf(
					"VALIDATION_ERROR: status %q is not allowed via update_agent_run_status (allowed: NEEDS_MANUAL_REVIEW, FAILED)",
					args.Status,
				)
			}

			var codePtr *string
			if args.FailureCode != nil {
				c := strings.TrimSpace(r.redactor.RedactString(*args.FailureCode))
				if utf8.RuneCountInString(c) > 100 {
					c = string([]rune(c)[:100])
				}
				if c != "" {
					codePtr = &c
				}
			}

			var msgPtr *string
			if args.FailureMessage != nil {
				m := strings.TrimSpace(r.redactor.RedactString(*args.FailureMessage))
				if utf8.RuneCountInString(m) > 1000 {
					m = string([]rune(m)[:1000])
				}
				if m != "" {
					msgPtr = &m
				}
			}

			r.emitToolStarted(ctx, st, ToolUpdateAgentRunStatus)
			resp, err := r.client.UpdateAgentRunStatus(ctx, st.GetRunID(), schemas.AgentRunStatusUpdate{
				Status:         status,
				FailureCode:    codePtr,
				FailureMessage: msgPtr,
			})
			if err != nil {
				r.emitToolFailed(ctx, st, ToolUpdateAgentRunStatus, err, map[string]any{"targetStatus": status})
				r.maybeRecordFatalCoreError(st, ToolUpdateAgentRunStatus, err)
				return UpdateAgentRunStatusResult{}, fmt.Errorf("%s", formatToolError(err, r.redactor))
			}

			codeStr := ""
			if codePtr != nil {
				codeStr = *codePtr
			}
			msgStr := ""
			if msgPtr != nil {
				msgStr = *msgPtr
			}
			st.MarkTerminalStatus(status, codeStr, msgStr)

			summary := fmt.Sprintf("Manual review required: %s", firstNonEmpty(msgStr, codeStr, "no safe automated proposal available"))
			if status == schemas.AgentRunStatusFailed {
				summary = fmt.Sprintf("Investigation failed: %s", firstNonEmpty(msgStr, codeStr, "technical error"))
			}

			r.emitToolSucceeded(ctx, st, ToolUpdateAgentRunStatus, summary, map[string]any{
				"status":      status,
				"failureCode": codeStr,
			})
			name := ToolUpdateAgentRunStatus
			r.emitEvent(ctx, st, schemas.AgentEventRunStatusChanged, &name, summary, map[string]any{
				"status":      status,
				"failureCode": codeStr,
			})

			return UpdateAgentRunStatusResult{
				RunID:   resp.ID,
				Status:  string(resp.Status),
				Message: fmt.Sprintf("Run transitioned to %s. Stop calling tools and provide a brief closing summary.", resp.Status),
			}, nil
		})
	})
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
