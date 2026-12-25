package tools

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	adkagent "google.golang.org/adk/agent"
	adktool "google.golang.org/adk/tool"
	"google.golang.org/adk/tool/functiontool"

	"solvio-agent/internal/schemas"
)

// llmAllowedEventTypes enforces Gap G2 ownership: lifecycle events are owned by
// the orchestrator and dedicated action/callback tools.
var llmAllowedEventTypes = map[schemas.AgentEventType]bool{
	schemas.AgentEventFactIdentified:      true,
	schemas.AgentEventReplanningStarted:   true,
	schemas.AgentEventReplanningCompleted: true,
	schemas.AgentEventAgentNote:           true,
}

// RecordAgentEventArgs holds input arguments for record_agent_event.
type RecordAgentEventArgs struct {
	EventType string         `json:"eventType" jsonschema:"Semantic event type: FACT_IDENTIFIED, REPLANNING_STARTED, REPLANNING_COMPLETED, or AGENT_NOTE."`
	ToolName  *string        `json:"toolName,omitempty" jsonschema:"Optional related tool name (max 120 chars)."`
	Summary   string         `json:"summary" jsonschema:"Concise 3-500 char factual summary for the operator timeline (no secrets, PII, or chain-of-thought)."`
	Details   map[string]any `json:"details,omitempty" jsonschema:"Optional structured factual metadata (no secrets, PII, raw prompts, or chain-of-thought)."`
}

// RecordAgentEventResult returns the persisted event summary to the model.
type RecordAgentEventResult struct {
	EventID    string `json:"eventId"`
	EventType  string `json:"eventType"`
	SequenceNo int    `json:"sequenceNo"`
	Summary    string `json:"summary"`
}

func (r *Registry) newRecordAgentEventTool() (adktool.Tool, error) {
	return functiontool.New(functiontool.Config{
		Name:        ToolRecordAgentEvent,
		Description: "Emit a sanitized semantic fact or replanning milestone to the case timeline (allowed: FACT_IDENTIFIED, REPLANNING_STARTED, REPLANNING_COMPLETED, AGENT_NOTE). Lifecycle events like RUN_STARTED, TOOL_CALL_*, PROPOSAL_CREATED, EVIDENCE_REQUESTED, and RUN_STATUS_CHANGED are emitted automatically.",
	}, func(ctx adkagent.ToolContext, args RecordAgentEventArgs) (RecordAgentEventResult, error) {
		st, err := r.resolveState(ctx)
		if err != nil {
			return RecordAgentEventResult{}, err
		}
		return withToolLock(st, func() (RecordAgentEventResult, error) {
			evType := schemas.AgentEventType(strings.TrimSpace(args.EventType))
			if !llmAllowedEventTypes[evType] {
				return RecordAgentEventResult{}, fmt.Errorf(
					"VALIDATION_ERROR: eventType %q is not callable via record_agent_event (allowed: FACT_IDENTIFIED, REPLANNING_STARTED, REPLANNING_COMPLETED, AGENT_NOTE)",
					args.EventType,
				)
			}

			var toolName *string
			if args.ToolName != nil {
				trimmed := strings.TrimSpace(r.redactor.RedactString(*args.ToolName))
				if utf8.RuneCountInString(trimmed) > 120 {
					trimmed = string([]rune(trimmed)[:120])
				}
				if trimmed != "" {
					toolName = &trimmed
				}
			}

			summary := r.redactor.SanitizeLogSummary(args.Summary)
			if utf8.RuneCountInString(summary) < 3 {
				return RecordAgentEventResult{}, fmt.Errorf("VALIDATION_ERROR: summary must be between 3 and 500 characters")
			}

			details := make(map[string]any, len(args.Details)+1)
			for k, v := range args.Details {
				details[k] = v
			}
			details["runId"] = st.GetRunID()
			sanitizedDetails := r.redactor.RedactDetails(details)

			evReq := schemas.AgentEventCreate{
				EventID:   uuid.NewString(),
				EventType: evType,
				ToolName:  toolName,
				Summary:   summary,
				Details:   sanitizedDetails,
			}

			resp, err := r.client.RecordAgentEvent(ctx, st.GetRunID(), evReq)
			if err != nil {
				return RecordAgentEventResult{}, fmt.Errorf("%s", formatToolError(err, r.redactor))
			}

			if evType == schemas.AgentEventReplanningStarted {
				st.IncrementReplanning()
				if r.onReplan != nil {
					r.onReplan()
				}
			}
			if evType == schemas.AgentEventFactIdentified || evType == schemas.AgentEventReplanningCompleted {
				st.RecordBusinessResult(summary)
			}
			r.recordCallMetric(ToolRecordAgentEvent, true)

			return RecordAgentEventResult{
				EventID:    resp.EventID,
				EventType:  string(resp.EventType),
				SequenceNo: resp.SequenceNo,
				Summary:    resp.Summary,
			}, nil
		})
	})
}
