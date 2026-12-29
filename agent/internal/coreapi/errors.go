package coreapi

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"solvio-agent/internal/schemas"
)

const (
	maxErrorMessageRunes = 512
	maxRetryAfterSeconds = math.MaxInt64 / int64(time.Second)
)

// TransientError represents a retryable transport, rate-limit (429), or server
// (5xx) failure. It must never be interpreted as a business fact (e.g. zero stock).
type TransientError struct {
	StatusCode int
	RetryAfter time.Duration
	Err        error
}

func (e *TransientError) Error() string {
	if e == nil || e.Err == nil {
		return "transient error"
	}
	return e.Err.Error()
}

func (e *TransientError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// BusinessRejectError represents a non-retryable domain rejection (e.g. 404 or
// 422 business rules such as WARRANTY_INELIGIBLE, INSUFFICIENT_STOCK).
type BusinessRejectError struct {
	Code       string
	Message    string
	StatusCode int
}

func (e *BusinessRejectError) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

// StateConflictError represents a non-retryable 409 lifecycle/idempotency
// conflict (e.g. CASE_NOT_INVESTIGATING, RUN_NOT_RUNNING, EVENT_ID_CONFLICT,
// PROPOSAL_ALREADY_EXISTS).
type StateConflictError struct {
	Code       string
	Message    string
	StatusCode int
}

func (e *StateConflictError) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

// ContractError represents a non-retryable validation, auth, redirect,
// malformed response, or lifecycle contract bug (400/401/403,
// INVALID_STATE_TRANSITION, INVALID_EVIDENCE_REF, or unexpected status).
type ContractError struct {
	Code       string
	Message    string
	StatusCode int
}

func (e *ContractError) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

// IdempotentSuccess wraps an idempotently replayed callback record.
// It is intentionally NOT an error.
type IdempotentSuccess struct {
	Record any
}

// ParseRetryAfter parses HTTP Retry-After header values in either delta-seconds
// (including "0") or HTTP-date format. Negative or invalid values return 0.
func ParseRetryAfter(headerVal string, now time.Time) time.Duration {
	trimmed := strings.TrimSpace(headerVal)
	if trimmed == "" {
		return 0
	}
	if secs, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		if secs >= maxRetryAfterSeconds {
			return time.Duration(math.MaxInt64)
		}
		return time.Duration(secs) * time.Second
	}
	if when, err := http.ParseTime(trimmed); err == nil {
		d := when.Sub(now)
		if d <= 0 {
			return 0
		}
		return d
	}
	return 0
}

// ParseErrorEnvelope decodes a Core Backend error envelope and classifies it
// strictly by HTTP status code and error.code (never inspecting error.message).
func ParseErrorEnvelope(statusCode int, retryAfter time.Duration, body []byte) error {
	return parseErrorEnvelopeWithRedactor(statusCode, retryAfter, body, defaultRedactor)
}

func parseErrorEnvelopeWithRedactor(statusCode int, retryAfter time.Duration, body []byte, r *Redactor) error {
	if r == nil {
		r = defaultRedactor
	}

	var env schemas.ErrorEnvelope
	code := ""
	msg := ""

	if len(body) > 0 && json.Unmarshal(body, &env) == nil {
		code = strings.TrimSpace(string(env.Error.Code))
		msg = sanitizeErrorMessage(env.Error.Message, r)
	}
	if msg == "" {
		if statusText := http.StatusText(statusCode); statusText != "" {
			msg = statusText
		} else {
			msg = fmt.Sprintf("HTTP %d", statusCode)
		}
	}

	switch {
	case statusCode == http.StatusTooManyRequests:
		if code == "" {
			code = string(schemas.ErrCodeRateLimited)
		}
		return &TransientError{
			StatusCode: statusCode,
			RetryAfter: retryAfter,
			Err:        fmt.Errorf("%s: %s", code, msg),
		}

	case statusCode >= 500 && statusCode <= 599:
		if code == "" {
			code = string(schemas.ErrCodeInternalError)
		}
		return &TransientError{
			StatusCode: statusCode,
			Err:        fmt.Errorf("%s: %s", code, msg),
		}

	case statusCode == http.StatusBadRequest:
		if code == "" {
			code = string(schemas.ErrCodeValidationError)
		}
		return &ContractError{Code: code, Message: msg, StatusCode: statusCode}

	case statusCode == http.StatusUnauthorized:
		if code == "" {
			code = string(schemas.ErrCodeInvalidServiceKey)
		}
		return &ContractError{Code: code, Message: msg, StatusCode: statusCode}

	case statusCode == http.StatusForbidden:
		if code == "" {
			code = string(schemas.ErrCodeForbiddenRole)
		}
		return &ContractError{Code: code, Message: msg, StatusCode: statusCode}

	case statusCode == http.StatusNotFound:
		if code == "" {
			code = string(schemas.ErrCodeNotFound)
		}
		return &BusinessRejectError{Code: code, Message: msg, StatusCode: statusCode}

	case statusCode == http.StatusConflict:
		if code == "" {
			code = string(schemas.ErrCodeConflict)
		}
		if code == string(schemas.ErrCodeInvalidStateTransition) {
			return &ContractError{Code: code, Message: msg, StatusCode: statusCode}
		}
		return &StateConflictError{Code: code, Message: msg, StatusCode: statusCode}

	case statusCode == http.StatusUnprocessableEntity:
		if code == "" {
			code = "UNPROCESSABLE_ENTITY"
		}
		if code == string(schemas.ErrCodeInvalidEvidenceRef) {
			return &ContractError{Code: code, Message: msg, StatusCode: statusCode}
		}
		return &BusinessRejectError{Code: code, Message: msg, StatusCode: statusCode}

	default:
		if code == "" {
			code = fmt.Sprintf("HTTP_%d", statusCode)
		}
		return &ContractError{Code: code, Message: msg, StatusCode: statusCode}
	}
}

func sanitizeErrorMessage(raw string, r *Redactor) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	redacted := strings.TrimSpace(r.RedactString(trimmed))
	if utf8.RuneCountInString(redacted) <= maxErrorMessageRunes {
		return redacted
	}
	runes := []rune(redacted)
	return string(runes[:maxErrorMessageRunes]) + "..."
}
