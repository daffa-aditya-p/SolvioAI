package agent

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"google.golang.org/adk/session"

	"solvio-agent/internal/coreapi"
	"solvio-agent/internal/schemas"
)

// MapADKEvent translates an ADK *session.Event into a sanitized canonical
// schemas.AgentEventCreate, or returns nil when the event must be suppressed.
//
// Per AI-AGENT-TECH-SPEC.md §3.3.1 #4 and §7.4:
//   - Never forward raw ADK events, partial chunks, hidden Thought parts, or
//     raw LLM text/chain-of-thought.
//   - Tool lifecycle events (TOOL_CALL_*) are emitted authoritatively by tool
//     handlers and IterationGuard to avoid duplicates.
//   - Only surfaced non-sensitive runtime error codes become sanitized AGENT_NOTE.
func MapADKEvent(runID string, ev *session.Event, redactor *coreapi.Redactor) *schemas.AgentEventCreate {
	if ev == nil || ev.Partial {
		return nil
	}
	if redactor == nil {
		redactor = coreapi.NewRedactor()
	}

	// Suppress any event carrying hidden reasoning/thought tokens or raw prose.
	if ev.ErrorCode == "" {
		return nil
	}

	code := strings.TrimSpace(redactor.RedactString(ev.ErrorCode))
	if code == "" {
		return nil
	}
	if utf8.RuneCountInString(code) > 80 {
		code = string([]rune(code)[:80])
	}

	summary := redactor.SanitizeLogSummary(fmt.Sprintf("Model runtime warning (%s)", code))
	if utf8.RuneCountInString(summary) < 3 {
		summary = "Model runtime warning"
	}

	return &schemas.AgentEventCreate{
		EventID:   uuid.NewString(),
		EventType: schemas.AgentEventAgentNote,
		Summary:   summary,
		Details: redactor.RedactDetails(map[string]any{
			"runId":     runID,
			"errorCode": code,
		}),
	}
}

// NewRunStartedEvent creates a canonical RUN_STARTED event tagged with runId.
func NewRunStartedEvent(runID, caseID string) schemas.AgentEventCreate {
	return schemas.AgentEventCreate{
		EventID:   uuid.NewString(),
		EventType: schemas.AgentEventRunStarted,
		Summary:   "KITO investigation started",
		Details: map[string]any{
			"runId":  runID,
			"caseId": caseID,
			"agent":  "kito",
		},
	}
}

// NewRunStatusChangedEvent creates a sanitized RUN_STATUS_CHANGED event tagged with runId.
// Summaries intentionally use CaseWorkspacePage.tsx attention-icon keywords on escalation/failure.
func NewRunStatusChangedEvent(runID string, status schemas.AgentRunStatus, failureCode, failureMessage *string, redactor *coreapi.Redactor) schemas.AgentEventCreate {
	if redactor == nil {
		redactor = coreapi.NewRedactor()
	}

	codeStr := ""
	if failureCode != nil {
		codeStr = strings.TrimSpace(redactor.RedactString(*failureCode))
	}
	msgStr := ""
	if failureMessage != nil {
		msgStr = strings.TrimSpace(redactor.RedactString(*failureMessage))
	}

	var summary string
	switch status {
	case schemas.AgentRunStatusNeedsManualReview:
		reason := firstNonEmpty(msgStr, codeStr, "manual review required")
		summary = fmt.Sprintf("Manual review required: %s", reason)
	case schemas.AgentRunStatusFailed:
		reason := firstNonEmpty(msgStr, codeStr, "technical failure")
		summary = fmt.Sprintf("Investigation failed: %s", reason)
	case schemas.AgentRunStatusNeedsInput:
		summary = "Additional evidence required before investigation can continue"
	case schemas.AgentRunStatusCompleted:
		summary = "Investigation completed with resolution proposal"
	default:
		summary = fmt.Sprintf("Run status changed to %s", status)
	}

	details := map[string]any{
		"runId":  runID,
		"status": status,
	}
	if codeStr != "" {
		details["failureCode"] = codeStr
	}

	return schemas.AgentEventCreate{
		EventID:   uuid.NewString(),
		EventType: schemas.AgentEventRunStatusChanged,
		Summary:   redactor.SanitizeLogSummary(summary),
		Details:   redactor.RedactDetails(details),
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
