package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"solvio-agent/internal/coreapi"
	"solvio-agent/internal/schemas"
)

// HeaderCoreServiceKey authenticates inbound Core Backend -> Agent dispatch requests.
const HeaderCoreServiceKey = "X-Core-Service-Key"

// requireCoreServiceKey verifies X-Core-Service-Key using constant-time comparison.
// Never accepts X-Agent-Service-Key, Bearer tokens, or query parameters.
func requireCoreServiceKey(expectedSecret string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := inboundRequestID(r)
		w.Header().Set(coreapi.HeaderRequestID, reqID)
		r = r.WithContext(coreapi.WithRequestID(r.Context(), reqID))

		provided := r.Header.Get(HeaderCoreServiceKey)
		if expectedSecret == "" ||
			provided == "" ||
			len(provided) != len(expectedSecret) ||
			subtle.ConstantTimeCompare([]byte(provided), []byte(expectedSecret)) != 1 {
			writeError(w, http.StatusUnauthorized, schemas.ErrCodeInvalidServiceKey, "Missing or invalid X-Core-Service-Key header", nil, reqID)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func inboundRequestID(r *http.Request) string {
	raw := strings.TrimSpace(r.Header.Get(coreapi.HeaderRequestID))
	if schemas.IsCanonicalUUID(raw) {
		return raw
	}
	return uuid.NewString()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code schemas.ErrorCode, message string, details []schemas.ErrorDetail, reqID string) {
	if reqID == "" {
		reqID = uuid.NewString()
	}
	writeJSON(w, status, schemas.ErrorEnvelope{
		Error: schemas.ErrorBody{
			Code:      code,
			Message:   message,
			Details:   details,
			RequestID: reqID,
		},
	})
}
