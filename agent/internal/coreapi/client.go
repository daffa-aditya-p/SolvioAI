package coreapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"solvio-agent/internal/config"
	"solvio-agent/internal/schemas"
)

const (
	// HeaderAgentServiceKey authenticates Agent -> Core requests.
	HeaderAgentServiceKey = "X-Agent-Service-Key"
	// HeaderRequestID propagates correlation IDs to Core Backend.
	HeaderRequestID = "X-Request-Id"

	maxResponseBytes = 4 << 20 // 4 MiB hard response cap

	defaultRequestTimeout        = 10 * time.Second
	defaultConnectTimeout        = 3 * time.Second
	defaultResponseHeaderTimeout = 7 * time.Second
)

type requestIDCtxKey struct{}

// WithRequestID stores a sanitized correlation ID in ctx.
func WithRequestID(ctx context.Context, id string) context.Context {
	clean := strings.TrimSpace(replaceControlChars(id))
	return context.WithValue(ctx, requestIDCtxKey{}, clean)
}

// RequestIDFromContext returns the sanitized correlation ID stored in ctx, or
// generates a new canonical UUID when absent or blank.
func RequestIDFromContext(ctx context.Context) string {
	if ctx != nil {
		if id, ok := ctx.Value(requestIDCtxKey{}).(string); ok {
			clean := strings.TrimSpace(replaceControlChars(id))
			if clean != "" {
				return clean
			}
		}
	}
	return uuid.NewString()
}

// Client is the single typed interface for all 9 Agent -> Core Backend calls.
type Client interface {
	GetCaseContext(ctx context.Context, caseID string) (*schemas.CaseContext, error)
	GetEvidenceStatus(ctx context.Context, caseID string) (*schemas.EvidenceStatusResponse, error)
	EvaluateWarranty(ctx context.Context, caseID string) (*schemas.WarrantyEvaluateResponse, error)
	SearchInventory(ctx context.Context, req schemas.InventorySearchRequest) (*schemas.InventorySearchResponse, error)
	SearchServiceSlots(ctx context.Context, req schemas.ServiceSlotSearchRequest) (*schemas.ServiceSlotSearchResponse, error)
	RequestAdditionalEvidence(ctx context.Context, caseID string, req schemas.EvidenceRequestCreate) (*schemas.EvidenceRequestResponse, error)
	RecordAgentEvent(ctx context.Context, runID string, req schemas.AgentEventCreate) (*schemas.AgentEvent, error)
	SubmitProposal(ctx context.Context, runID string, req schemas.ResolutionProposal) (*schemas.ProposalDetail, error)
	UpdateAgentRunStatus(ctx context.Context, runID string, req schemas.AgentRunStatusUpdate) (*schemas.AgentRunSummary, error)
}

// Option customizes HTTPClient construction.
type Option func(*HTTPClient)

// WithRetryPolicy overrides the default transient-only retry policy.
func WithRetryPolicy(policy RetryPolicy) Option {
	return func(c *HTTPClient) {
		c.retryPolicy = policy
	}
}

// WithRedactor overrides the default secret/PII redactor.
func WithRedactor(redactor *Redactor) Option {
	return func(c *HTTPClient) {
		if redactor != nil {
			c.redactor = redactor
		}
	}
}

// HTTPClient implements Client over a single configured net/http.Client.
type HTTPClient struct {
	baseURL     string
	secret      string
	httpClient  *http.Client
	timeout     time.Duration
	retryPolicy RetryPolicy
	redactor    *Redactor
	validator   *validator.Validate
}

var _ Client = (*HTTPClient)(nil)

// NewHTTPClient creates the shared Core Backend HTTP client with spec timeouts,
// redirect refusal, secret redaction, and manual transient-only retries.
func NewHTTPClient(cfg config.Config, opts ...Option) (*HTTPClient, error) {
	baseURL, err := normalizeBaseURL(cfg.CoreBackendBaseURL)
	if err != nil {
		return nil, err
	}

	timeout := cfg.CoreAPITimeout
	if timeout == 0 {
		timeout = defaultRequestTimeout
	}
	if timeout < 0 {
		return nil, fmt.Errorf("core API timeout must be positive")
	}

	connectTimeout := cfg.CoreAPIConnectTimeout
	if connectTimeout == 0 {
		connectTimeout = min(defaultConnectTimeout, timeout)
	}
	if connectTimeout < 0 {
		return nil, fmt.Errorf("core API connect timeout must be positive")
	}

	headerTimeout := cfg.CoreAPIResponseHeaderTimeout
	if headerTimeout == 0 {
		headerTimeout = min(defaultResponseHeaderTimeout, timeout)
	}
	if headerTimeout < 0 {
		return nil, fmt.Errorf("core API response header timeout must be positive")
	}

	dialer := &net.Dialer{
		Timeout:   connectTimeout,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		ResponseHeaderTimeout: headerTimeout,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
	}

	client := &HTTPClient{
		baseURL: baseURL,
		secret:  cfg.AgentToCoreSecret,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   timeout,
			// Never follow redirects so X-Agent-Service-Key cannot leak to another host.
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		timeout:     timeout,
		retryPolicy: DefaultRetryPolicy(),
		redactor:    NewRedactor(cfg.AgentToCoreSecret, cfg.CoreToAgentSecret, cfg.GeminiAPIKey),
		validator:   schemas.NewValidator(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(client)
		}
	}
	return client, nil
}

// GetCaseContext calls GET /internal/v1/agent-tools/cases/{caseId}/context.
func (c *HTTPClient) GetCaseContext(ctx context.Context, caseID string) (*schemas.CaseContext, error) {
	if err := validateCanonicalUUID("caseId", caseID); err != nil {
		return nil, err
	}
	var out schemas.CaseContext
	path := "/internal/v1/agent-tools/cases/" + caseID + "/context"
	if _, err := c.doJSON(ctx, http.MethodGet, path, nil, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetEvidenceStatus calls GET /internal/v1/agent-tools/cases/{caseId}/evidence-status.
func (c *HTTPClient) GetEvidenceStatus(ctx context.Context, caseID string) (*schemas.EvidenceStatusResponse, error) {
	if err := validateCanonicalUUID("caseId", caseID); err != nil {
		return nil, err
	}
	var out schemas.EvidenceStatusResponse
	path := "/internal/v1/agent-tools/cases/" + caseID + "/evidence-status"
	if _, err := c.doJSON(ctx, http.MethodGet, path, nil, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return &out, nil
}

// EvaluateWarranty calls POST /internal/v1/agent-tools/warranty/evaluate.
func (c *HTTPClient) EvaluateWarranty(ctx context.Context, caseID string) (*schemas.WarrantyEvaluateResponse, error) {
	if err := validateCanonicalUUID("caseId", caseID); err != nil {
		return nil, err
	}
	req := schemas.WarrantyEvaluateRequest{CaseID: caseID}
	var out schemas.WarrantyEvaluateResponse
	if _, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/agent-tools/warranty/evaluate", req, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return &out, nil
}

// SearchInventory calls POST /internal/v1/agent-tools/inventory/search.
// IncludeAlternatives is always serialized explicitly as a boolean.
func (c *HTTPClient) SearchInventory(ctx context.Context, req schemas.InventorySearchRequest) (*schemas.InventorySearchResponse, error) {
	if err := validateCanonicalUUID("caseId", req.CaseID); err != nil {
		return nil, err
	}
	if err := validateCanonicalUUID("componentId", req.ComponentID); err != nil {
		return nil, err
	}
	if req.PreferredWarehouseID != nil {
		if err := validateCanonicalUUID("preferredWarehouseId", *req.PreferredWarehouseID); err != nil {
			return nil, err
		}
	}
	if req.Quantity < 1 {
		return nil, validationContractError("quantity must be >= 1")
	}

	var out schemas.InventorySearchResponse
	if _, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/agent-tools/inventory/search", req, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return &out, nil
}

// SearchServiceSlots calls POST /internal/v1/agent-tools/service-slots/search.
func (c *HTTPClient) SearchServiceSlots(ctx context.Context, req schemas.ServiceSlotSearchRequest) (*schemas.ServiceSlotSearchResponse, error) {
	if err := validateCanonicalUUID("caseId", req.CaseID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.ServiceAreaCode) == "" {
		return nil, validationContractError("serviceAreaCode must not be empty")
	}
	fromTime, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(req.FromDate))
	if err != nil {
		return nil, validationContractError("fromDate must be a valid RFC3339 timestamp")
	}
	toTime, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(req.ToDate))
	if err != nil {
		return nil, validationContractError("toDate must be a valid RFC3339 timestamp")
	}
	if toTime.Before(fromTime) {
		return nil, validationContractError("toDate must not be earlier than fromDate")
	}

	var out schemas.ServiceSlotSearchResponse
	if _, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/agent-tools/service-slots/search", req, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return &out, nil
}

// RequestAdditionalEvidence calls POST /internal/v1/agent-tools/cases/{caseId}/evidence-requests.
func (c *HTTPClient) RequestAdditionalEvidence(ctx context.Context, caseID string, req schemas.EvidenceRequestCreate) (*schemas.EvidenceRequestResponse, error) {
	if err := validateCanonicalUUID("caseId", caseID); err != nil {
		return nil, err
	}
	if !req.RequestType.IsValid() {
		return nil, validationContractError(fmt.Sprintf("unsupported requestType %q", req.RequestType))
	}
	msgLen := utf8.RuneCountInString(strings.TrimSpace(req.MessageForCustomerService))
	if msgLen < 5 || msgLen > 500 {
		return nil, validationContractError("messageForCustomerService must be between 5 and 500 characters")
	}

	var out schemas.EvidenceRequestResponse
	path := "/internal/v1/agent-tools/cases/" + caseID + "/evidence-requests"
	if _, err := c.doJSON(ctx, http.MethodPost, path, req, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return &out, nil
}

// RecordAgentEvent calls POST /internal/v1/agent-runs/{runId}/events.
// Summary and Details are deterministically redacted before transmission.
func (c *HTTPClient) RecordAgentEvent(ctx context.Context, runID string, req schemas.AgentEventCreate) (*schemas.AgentEvent, error) {
	if err := validateCanonicalUUID("runId", runID); err != nil {
		return nil, err
	}
	if err := validateCanonicalUUID("eventId", req.EventID); err != nil {
		return nil, err
	}
	if !req.EventType.IsValid() {
		return nil, validationContractError(fmt.Sprintf("unsupported eventType %q", req.EventType))
	}
	if req.ToolName != nil && utf8.RuneCountInString(*req.ToolName) > 120 {
		return nil, validationContractError("toolName must not exceed 120 characters")
	}

	sanitized := req
	sanitized.Summary = c.redactor.SanitizeLogSummary(req.Summary)
	summaryLen := utf8.RuneCountInString(sanitized.Summary)
	if summaryLen < 3 || summaryLen > 500 {
		return nil, validationContractError("summary must be between 3 and 500 characters")
	}
	if req.Details != nil {
		sanitized.Details = c.redactor.RedactDetails(req.Details)
	}

	var out schemas.AgentEvent
	path := "/internal/v1/agent-runs/" + runID + "/events"
	if _, err := c.doJSON(ctx, http.MethodPost, path, sanitized, &out, http.StatusOK, http.StatusCreated); err != nil {
		return nil, err
	}
	return &out, nil
}

// SubmitProposal calls POST /internal/v1/agent-runs/{runId}/proposals.
// Accepts both HTTP 200 (spec replay) and HTTP 201 (create & live NestJS replay),
// preserves caller EvidenceIDs ordering, and normalizes nil EvidenceIDs to [].
func (c *HTTPClient) SubmitProposal(ctx context.Context, runID string, req schemas.ResolutionProposal) (*schemas.ProposalDetail, error) {
	if err := validateCanonicalUUID("runId", runID); err != nil {
		return nil, err
	}

	payload := req
	if payload.EvidenceIDs == nil {
		payload.EvidenceIDs = []string{}
	}
	if err := schemas.ValidateResolutionProposal(c.validator, payload, 0); err != nil {
		return nil, validationContractError(err.Error())
	}

	var out schemas.ProposalDetail
	path := "/internal/v1/agent-runs/" + runID + "/proposals"
	statusCode, err := c.doJSON(ctx, http.MethodPost, path, payload, &out, http.StatusOK, http.StatusCreated)
	if err != nil {
		return nil, err
	}
	idemp := statusCode == http.StatusOK || (out.Duplicate != nil && *out.Duplicate)
	out.Duplicate = &idemp
	return &out, nil
}

// UpdateAgentRunStatus calls PATCH /internal/v1/agent-runs/{runId}/status.
// Rejects QUEUED and CANCELLED before touching the network.
func (c *HTTPClient) UpdateAgentRunStatus(ctx context.Context, runID string, req schemas.AgentRunStatusUpdate) (*schemas.AgentRunSummary, error) {
	if err := validateCanonicalUUID("runId", runID); err != nil {
		return nil, err
	}
	if !schemas.IsAgentAllowedRunStatus(req.Status) {
		return nil, validationContractError(fmt.Sprintf("status %q is not allowed for agent service updates", req.Status))
	}
	if req.FailureCode != nil && utf8.RuneCountInString(*req.FailureCode) > 100 {
		return nil, validationContractError("failureCode must not exceed 100 characters")
	}

	payload := req
	if req.FailureMessage != nil {
		redacted := strings.TrimSpace(c.redactor.RedactString(*req.FailureMessage))
		if utf8.RuneCountInString(redacted) > 1000 {
			runes := []rune(redacted)
			redacted = string(runes[:1000])
		}
		payload.FailureMessage = &redacted
	}

	var out schemas.AgentRunSummary
	path := "/internal/v1/agent-runs/" + runID + "/status"
	if _, err := c.doJSON(ctx, http.MethodPatch, path, payload, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *HTTPClient) doJSON(
	ctx context.Context,
	method string,
	path string,
	reqBody any,
	respOut any,
	acceptedStatuses ...int,
) (int, error) {
	var payload []byte
	if reqBody != nil {
		var err error
		payload, err = json.Marshal(reqBody)
		if err != nil {
			return 0, validationContractError(fmt.Sprintf("failed to marshal request body: %s", err))
		}
	}

	requestID := RequestIDFromContext(ctx)
	fullURL := c.baseURL + path
	var statusCode int

	err := DoWithRetry(ctx, c.retryPolicy, func(_ int) error {
		attemptCtx, cancel := context.WithTimeout(ctx, c.timeout)
		defer cancel()

		var bodyReader io.Reader
		if reqBody != nil {
			bodyReader = bytes.NewReader(payload)
		}

		req, err := http.NewRequestWithContext(attemptCtx, method, fullURL, bodyReader)
		if err != nil {
			return validationContractError(fmt.Sprintf("failed to build request: %s", c.redactor.RedactString(err.Error())))
		}
		req.Header.Set(HeaderAgentServiceKey, c.secret)
		req.Header.Set(HeaderRequestID, requestID)
		req.Header.Set("Accept", "application/json")
		if reqBody != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return &TransientError{
				StatusCode: 0,
				Err:        fmt.Errorf("coreapi %s %s: %s", method, path, c.redactor.RedactString(err.Error())),
			}
		}
		defer func() {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
		}()

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
		if readErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return &TransientError{
				StatusCode: resp.StatusCode,
				Err:        fmt.Errorf("coreapi read %s %s: %s", method, path, c.redactor.RedactString(readErr.Error())),
			}
		}
		if len(body) > maxResponseBytes {
			return &ContractError{
				Code:       string(schemas.ErrCodeInternalError),
				Message:    "response body exceeded 4 MiB limit",
				StatusCode: resp.StatusCode,
			}
		}

		if !containsStatus(acceptedStatuses, resp.StatusCode) {
			retryAfter := ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
			return parseErrorEnvelopeWithRedactor(resp.StatusCode, retryAfter, body, c.redactor)
		}

		statusCode = resp.StatusCode
		if respOut != nil {
			if err := json.Unmarshal(body, respOut); err != nil {
				return &ContractError{
					Code:       string(schemas.ErrCodeInternalError),
					Message:    "invalid JSON response from Core Backend",
					StatusCode: resp.StatusCode,
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return statusCode, nil
}

func containsStatus(accepted []int, code int) bool {
	for _, s := range accepted {
		if s == code {
			return true
		}
	}
	return false
}

func validateCanonicalUUID(field, value string) error {
	if !schemas.IsCanonicalUUID(value) {
		return validationContractError(fmt.Sprintf("%s must be a canonical 36-char UUID", field))
	}
	return nil
}

func validationContractError(msg string) *ContractError {
	return &ContractError{
		Code:       string(schemas.ErrCodeValidationError),
		Message:    msg,
		StatusCode: http.StatusBadRequest,
	}
}

func normalizeBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("CORE_BACKEND_BASE_URL must not be empty")
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return "", fmt.Errorf("CORE_BACKEND_BASE_URL must not contain whitespace")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("CORE_BACKEND_BASE_URL is invalid: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" || u.Opaque != "" {
		return "", fmt.Errorf("CORE_BACKEND_BASE_URL scheme must be http or https")
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("CORE_BACKEND_BASE_URL must include a non-empty host")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("CORE_BACKEND_BASE_URL must not include credentials, query, or fragment")
	}
	return strings.TrimRight(trimmed, "/"), nil
}
