package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"solvio-agent/internal/config"
	"solvio-agent/internal/coreapi"
	"solvio-agent/internal/schemas"
)

const maxDispatchBodyBytes = 64 << 10 // 64 KiB

type dispatchHandler struct {
	ready       func() (bool, []string)
	runnerReady func() bool
	execMode    config.ExecutionMode
	dispatchFn  DispatchFuncs
}

// DispatchFuncs wires async and sync dispatch functions cleanly.
type DispatchFuncs struct {
	Async func(runID, caseID string) (alreadyRunning bool)
	Sync  func(r *http.Request, runID, caseID string) (alreadyRunning bool, status schemas.AgentRunStatus)
}

func (h *dispatchHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reqID := coreapi.RequestIDFromContext(r.Context())

	if h.ready != nil {
		if ok, missing := h.ready(); !ok {
			details := make([]schemas.ErrorDetail, 0, len(missing))
			for _, m := range missing {
				details = append(details, schemas.ErrorDetail{
					"field":   m,
					"message": "required runtime configuration is missing or placeholder",
				})
			}
			writeError(w, http.StatusServiceUnavailable, schemas.ErrorCode("SERVICE_UNAVAILABLE"), "Agent service is not ready to accept runs", details, reqID)
			return
		}
	}
	if (h.runnerReady != nil && !h.runnerReady()) ||
		(h.execMode == config.ExecutionModeSync && h.dispatchFn.Sync == nil) ||
		(h.execMode != config.ExecutionModeSync && h.dispatchFn.Async == nil) {
		writeError(w, http.StatusServiceUnavailable, schemas.ErrorCode("SERVICE_UNAVAILABLE"), "Agent runner is not initialized", nil, reqID)
		return
	}

	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		mediaType := strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
		if mediaType != "application/json" {
			writeError(w, http.StatusBadRequest, schemas.ErrCodeValidationError, "Content-Type must be application/json", nil, reqID)
			return
		}
	}

	limited := io.LimitReader(r.Body, maxDispatchBodyBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		writeError(w, http.StatusBadRequest, schemas.ErrCodeValidationError, "Failed to read request body", nil, reqID)
		return
	}
	if len(raw) > maxDispatchBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, schemas.ErrCodeValidationError, "Request body exceeds maximum allowed size", nil, reqID)
		return
	}

	req, errDetails := parseStrictDispatchRequest(raw)
	if len(errDetails) > 0 {
		writeError(w, http.StatusBadRequest, schemas.ErrCodeValidationError, "Invalid dispatch payload", errDetails, reqID)
		return
	}

	if h.execMode == config.ExecutionModeSync {
		alreadyRunning, status := h.dispatchFn.Sync(r, req.RunID, req.CaseID)
		writeJSON(w, http.StatusOK, schemas.AgentDispatchResponse{
			Accepted:       true,
			RunID:          req.RunID,
			AlreadyRunning: alreadyRunning,
			Status:         status,
		})
		return
	}

	alreadyRunning := h.dispatchFn.Async(req.RunID, req.CaseID)
	writeJSON(w, http.StatusAccepted, schemas.AgentDispatchResponse{
		Accepted:       true,
		RunID:          req.RunID,
		AlreadyRunning: alreadyRunning,
	})
}

func parseStrictDispatchRequest(raw []byte) (schemas.AgentDispatchRequest, []schemas.ErrorDetail) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return schemas.AgentDispatchRequest{}, []schemas.ErrorDetail{{"message": "request body must be a JSON object"}}
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()

	var req schemas.AgentDispatchRequest
	if err := dec.Decode(&req); err != nil {
		return schemas.AgentDispatchRequest{}, []schemas.ErrorDetail{{"message": "invalid JSON payload: " + err.Error()}}
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return schemas.AgentDispatchRequest{}, []schemas.ErrorDetail{{"message": "request body must contain a single JSON object"}}
	}

	// Reject duplicate keys explicitly.
	if hasDuplicateTopLevelKeys(trimmed) {
		return schemas.AgentDispatchRequest{}, []schemas.ErrorDetail{{"message": "request body must not contain duplicate keys"}}
	}

	var details []schemas.ErrorDetail
	if !schemas.IsCanonicalUUID(req.RunID) {
		details = append(details, schemas.ErrorDetail{
			"field":   "runId",
			"message": "runId must be a canonical 36-char UUID",
		})
	}
	if !schemas.IsCanonicalUUID(req.CaseID) {
		details = append(details, schemas.ErrorDetail{
			"field":   "caseId",
			"message": "caseId must be a canonical 36-char UUID",
		})
	}
	return req, details
}

func hasDuplicateTopLevelKeys(data []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return false
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return false
	}
	seen := make(map[string]bool)
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return false
		}
		k, ok := kTok.(string)
		if !ok {
			return false
		}
		if seen[k] {
			return true
		}
		seen[k] = true
		var sink json.RawMessage
		if err := dec.Decode(&sink); err != nil {
			return false
		}
	}
	return false
}
