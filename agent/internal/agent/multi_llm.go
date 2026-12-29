package agent

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	adkmodel "google.golang.org/adk/model"
	"google.golang.org/genai"

	"solvio-agent/internal/coreapi"
)

// ProviderRole distinguishes round-robin primary providers from emergency-only fallbacks.
type ProviderRole string

const (
	ProviderRolePrimary   ProviderRole = "primary"
	ProviderRoleEmergency ProviderRole = "emergency"
)

// ProviderErrorKind classifies upstream LLM failure modes for cooldown and observability.
type ProviderErrorKind string

const (
	ErrKindRateLimit       ProviderErrorKind = "rate_limit"
	ErrKindHighDemand      ProviderErrorKind = "high_demand"
	ErrKindAuth            ProviderErrorKind = "auth_error"
	ErrKindModelNotFound   ProviderErrorKind = "model_not_found"
	ErrKindTimeout         ProviderErrorKind = "timeout"
	ErrKindServerError     ProviderErrorKind = "server_error"
	ErrKindNetwork         ProviderErrorKind = "network_error"
	ErrKindInvalidResponse ProviderErrorKind = "invalid_response"
	ErrKindEmptyResponse   ProviderErrorKind = "empty_response"
	ErrKindBadRequest      ProviderErrorKind = "bad_request"
	ErrKindUnknown         ProviderErrorKind = "unknown_error"
)

// ProviderError represents a redacted, classified failure from one upstream LLM provider.
type ProviderError struct {
	Provider   string
	Kind       ProviderErrorKind
	StatusCode int
	RetryAfter time.Duration
	Message    string
}

func (e *ProviderError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("provider %s (%s, HTTP %d): %s", e.Provider, e.Kind, e.StatusCode, e.Message)
	}
	return fmt.Sprintf("provider %s (%s): %s", e.Provider, e.Kind, e.Message)
}

func newProviderError(provider string, kind ProviderErrorKind, statusCode int, retryAfter time.Duration, msg string) *ProviderError {
	return &ProviderError{
		Provider:   provider,
		Kind:       kind,
		StatusCode: statusCode,
		RetryAfter: retryAfter,
		Message:    strings.TrimSpace(msg),
	}
}

// ProviderEntry describes a single configured LLM provider slot inside MultiLLM.
type ProviderEntry struct {
	Name     string
	Model    string
	Role     ProviderRole
	LLM      adkmodel.LLM
	IsGemini bool
}

// ProviderStatusSnapshot exposes secret-free health/cooldown metrics for GET /api/meta.
type ProviderStatusSnapshot struct {
	Name                     string `json:"name"`
	Role                     string `json:"role"`
	Model                    string `json:"model"`
	Configured               bool   `json:"configured"`
	State                    string `json:"state"` // healthy | cooldown | unconfigured
	CooldownUntil            string `json:"cooldownUntil,omitempty"`
	CooldownSecondsRemaining int64  `json:"cooldownSecondsRemaining,omitempty"`
	RequestsTotal            int64  `json:"requestsTotal"`
	SuccessesTotal           int64  `json:"successesTotal"`
	FailuresTotal            int64  `json:"failuresTotal"`
	FailoversFromTotal       int64  `json:"failoversFromTotal"`
	LastErrorKind            string `json:"lastErrorKind,omitempty"`
	LastErrorAt              string `json:"lastErrorAt,omitempty"`
}

// MultiLLMConfig configures MultiLLM rotation, per-attempt timeout, and cooldowns.
type MultiLLMConfig struct {
	Primaries       []ProviderEntry
	Emergency       []ProviderEntry
	Unconfigured    []ProviderStatusSnapshot
	ProviderTimeout time.Duration
	DefaultCooldown time.Duration
	Redactor        *coreapi.Redactor
	Logger          *slog.Logger
	Now             func() time.Time
}

type providerRuntime struct {
	entry ProviderEntry

	mu            sync.Mutex
	cooldownUntil time.Time
	lastErrorKind ProviderErrorKind
	lastErrorAt   time.Time

	requestsTotal      atomic.Int64
	successesTotal     atomic.Int64
	failuresTotal      atomic.Int64
	failoversFromTotal atomic.Int64
}

// RunLLMState tracks the sticky rotated provider for a single agent run so
// multi-turn tool calls stay on one provider unless it errors and fails over.
type RunLLMState struct {
	mu          sync.Mutex
	initialized bool
	primarySeq  []int
	activePos   int // index into primarySeq; -1 means already shifted to emergency
}

type runLLMStateCtxKey struct{}

// WithRunLLMState attaches a fresh per-run rotation state to ctx.
func WithRunLLMState(ctx context.Context) context.Context {
	return context.WithValue(ctx, runLLMStateCtxKey{}, &RunLLMState{})
}

func getRunLLMState(ctx context.Context) *RunLLMState {
	if ctx == nil {
		return nil
	}
	st, _ := ctx.Value(runLLMStateCtxKey{}).(*RunLLMState)
	return st
}

// MultiLLM implements adkmodel.LLM with round-robin rotation across primary
// providers (Gemini 1 -> Groq -> Gemini 2), circuit-breaker cooldowns on
// rate-limit/high-demand/auth/timeout/malformed errors, and emergency-only
// fallback (NVIDIA NIM) when all primary providers fail or are in cooldown.
type MultiLLM struct {
	primaries       []*providerRuntime
	emergency       []*providerRuntime
	unconfigured    []ProviderStatusSnapshot
	providerTimeout time.Duration
	defaultCooldown time.Duration
	redactor        *coreapi.Redactor
	logger          *slog.Logger
	now             func() time.Time

	nextPrimaryStart atomic.Uint64
}

// NewMultiLLM constructs a MultiLLM coordinator. At least one primary or emergency
// provider must be configured.
func NewMultiLLM(cfg MultiLLMConfig) (*MultiLLM, error) {
	if len(cfg.Primaries) == 0 && len(cfg.Emergency) == 0 {
		return nil, fmt.Errorf("at least one LLM provider must be configured")
	}
	if cfg.ProviderTimeout <= 0 {
		cfg.ProviderTimeout = 25 * time.Second
	}
	if cfg.DefaultCooldown <= 0 {
		cfg.DefaultCooldown = 30 * time.Second
	}
	if cfg.Redactor == nil {
		cfg.Redactor = coreapi.NewRedactor()
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	m := &MultiLLM{
		primaries:       make([]*providerRuntime, 0, len(cfg.Primaries)),
		emergency:       make([]*providerRuntime, 0, len(cfg.Emergency)),
		unconfigured:    append([]ProviderStatusSnapshot(nil), cfg.Unconfigured...),
		providerTimeout: cfg.ProviderTimeout,
		defaultCooldown: cfg.DefaultCooldown,
		redactor:        cfg.Redactor,
		logger:          cfg.Logger,
		now:             cfg.Now,
	}
	for _, p := range cfg.Primaries {
		if p.LLM == nil {
			continue
		}
		if p.Role == "" {
			p.Role = ProviderRolePrimary
		}
		m.primaries = append(m.primaries, &providerRuntime{entry: p})
	}
	for _, e := range cfg.Emergency {
		if e.LLM == nil {
			continue
		}
		if e.Role == "" {
			e.Role = ProviderRoleEmergency
		}
		m.emergency = append(m.emergency, &providerRuntime{entry: e})
	}
	if len(m.primaries) == 0 && len(m.emergency) == 0 {
		return nil, fmt.Errorf("at least one non-nil LLM provider must be configured")
	}
	return m, nil
}

// Name returns the composite router identifier.
func (m *MultiLLM) Name() string {
	return "kito-multi-llm"
}

// GenerateContent routes the request through the rotated primary ring, failing
// over cleanly on detected errors and invoking emergency providers only when
// all primary providers fail or are in cooldown.
func (m *MultiLLM) GenerateContent(ctx context.Context, req *adkmodel.LLMRequest, stream bool) iter.Seq2[*adkmodel.LLMResponse, error] {
	return func(yield func(*adkmodel.LLMResponse, error) bool) {
		resp, err := m.generateWithFailover(ctx, req, stream)
		if err != nil {
			yield(nil, err)
			return
		}
		yield(resp, nil)
	}
}

func (m *MultiLLM) generateWithFailover(ctx context.Context, req *adkmodel.LLMRequest, stream bool) (*adkmodel.LLMResponse, error) {
	runState := getRunLLMState(ctx)
	plan := m.buildAttemptPlan(runState)

	var errs []string
	var prevFailed *providerRuntime

	for _, candidate := range plan {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if prevFailed != nil {
			prevFailed.failoversFromTotal.Add(1)
			m.logger.Warn("failing over to next LLM provider",
				"fromProvider", prevFailed.entry.Name,
				"toProvider", candidate.rt.entry.Name,
				"toRole", string(candidate.rt.entry.Role),
				"toModel", candidate.rt.entry.Model,
			)
		}

		resp, err := m.tryProvider(ctx, candidate.rt, req, stream)
		if err == nil {
			m.markSuccess(candidate.rt)
			if runState != nil && candidate.posInSeq >= -1 {
				runState.mu.Lock()
				runState.activePos = candidate.posInSeq
				runState.mu.Unlock()
			}
			return resp, nil
		}

		// Parent context cancelled or entire run timed out: abort immediately.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		pErr := m.classifyAnyError(candidate.rt.entry.Name, err)
		cooldown := m.computeCooldown(pErr)
		m.markFailure(candidate.rt, pErr.Kind, cooldown)

		m.logger.Warn("LLM provider attempt failed",
			"provider", candidate.rt.entry.Name,
			"role", string(candidate.rt.entry.Role),
			"model", candidate.rt.entry.Model,
			"errorKind", string(pErr.Kind),
			"statusCode", pErr.StatusCode,
			"cooldownSeconds", int(cooldown.Seconds()),
			"error", m.redactor.RedactString(pErr.Message),
		)

		errs = append(errs, m.redactor.RedactString(pErr.Error()))
		prevFailed = candidate.rt
	}

	if len(errs) == 0 {
		return nil, fmt.Errorf("no LLM providers available")
	}
	return nil, fmt.Errorf("all LLM providers failed: %s", strings.Join(errs, " | "))
}

type attemptCandidate struct {
	rt       *providerRuntime
	posInSeq int // index in runState.primarySeq, or -1 for emergency
}

func (m *MultiLLM) buildAttemptPlan(runState *RunLLMState) []attemptCandidate {
	now := m.now()
	plan := make([]attemptCandidate, 0, len(m.primaries)+len(m.emergency))

	// Determine rotated primary sequence (sticky per run when RunLLMState is attached).
	seq := m.selectPrimarySequence(runState)

	// 1. Healthy (non-cooldown) primary providers in rotated order.
	var cooledPrimaries []attemptCandidate
	for _, pos := range seq.order {
		rt := m.primaries[pos.idx]
		if !m.isInCooldown(rt, now) {
			plan = append(plan, attemptCandidate{rt: rt, posInSeq: pos.pos})
		} else {
			cooledPrimaries = append(cooledPrimaries, attemptCandidate{rt: rt, posInSeq: pos.pos})
		}
	}

	// 2. Healthy emergency providers (invoked ONLY after all healthy primaries fail,
	// or immediately when all primaries are currently in cooldown).
	var cooledEmergency []attemptCandidate
	for _, rt := range m.emergency {
		if !m.isInCooldown(rt, now) {
			plan = append(plan, attemptCandidate{rt: rt, posInSeq: -1})
		} else {
			cooledEmergency = append(cooledEmergency, attemptCandidate{rt: rt, posInSeq: -1})
		}
	}

	// 3. Last-resort probes if everything is in cooldown: probe soonest-expiring
	// primary first, then soonest-expiring emergency so recovery is automatic.
	sortByCooldownExpiry(cooledPrimaries)
	sortByCooldownExpiry(cooledEmergency)
	plan = append(plan, cooledPrimaries...)
	plan = append(plan, cooledEmergency...)

	return plan
}

type seqEntry struct {
	pos int
	idx int
}

type selectedSequence struct {
	order []seqEntry
}

func (m *MultiLLM) selectPrimarySequence(runState *RunLLMState) selectedSequence {
	n := len(m.primaries)
	if n == 0 {
		return selectedSequence{}
	}

	if runState == nil {
		start := int(m.nextPrimaryStart.Add(1)-1) % n
		order := make([]seqEntry, n)
		for i := 0; i < n; i++ {
			order[i] = seqEntry{pos: i, idx: (start + i) % n}
		}
		return selectedSequence{order: order}
	}

	runState.mu.Lock()
	defer runState.mu.Unlock()
	if !runState.initialized {
		start := int(m.nextPrimaryStart.Add(1)-1) % n
		runState.primarySeq = make([]int, n)
		for i := 0; i < n; i++ {
			runState.primarySeq[i] = (start + i) % n
		}
		runState.activePos = 0
		runState.initialized = true
	}

	startPos := runState.activePos
	if startPos < 0 || startPos >= n {
		// Previously shifted to emergency mid-run: keep trying remaining healthy
		// primaries from 0 only if they recover, else emergency stays next.
		startPos = 0
	}
	order := make([]seqEntry, 0, n)
	for offset := 0; offset < n; offset++ {
		pos := (startPos + offset) % n
		order = append(order, seqEntry{pos: pos, idx: runState.primarySeq[pos]})
	}
	return selectedSequence{order: order}
}

func (m *MultiLLM) tryProvider(ctx context.Context, rt *providerRuntime, req *adkmodel.LLMRequest, stream bool) (*adkmodel.LLMResponse, error) {
	rt.requestsTotal.Add(1)

	attemptCtx, cancel := context.WithTimeout(ctx, m.providerTimeout)
	defer cancel()

	clonedReq := cloneRequestForProvider(req, rt.entry)
	var finalResp *adkmodel.LLMResponse
	for resp, err := range rt.entry.LLM.GenerateContent(attemptCtx, clonedReq, stream) {
		if err != nil {
			return nil, err
		}
		if resp == nil {
			continue
		}
		if resp.ErrorCode != "" || resp.ErrorMessage != "" {
			raw := strings.TrimSpace(resp.ErrorCode + " " + resp.ErrorMessage)
			return nil, classifyProviderTextError(rt.entry.Name, 0, 0, raw, m.redactor)
		}
		if !resp.Partial {
			finalResp = resp
		}
	}

	if finalResp == nil || finalResp.Content == nil || len(finalResp.Content.Parts) == 0 {
		return nil, newProviderError(rt.entry.Name, ErrKindEmptyResponse, 0, 0, "provider returned empty response")
	}
	return finalResp, nil
}

func cloneRequestForProvider(req *adkmodel.LLMRequest, entry ProviderEntry) *adkmodel.LLMRequest {
	if req == nil {
		return nil
	}
	cp := *req
	cp.Model = entry.Model
	if req.Config != nil {
		cfgCopy := *req.Config
		// Gemini 3.5 Flash-Lite defaults to minimal thinking, which can terminate
		// multi-step tool chains prematurely. Apply MEDIUM thinking only on gemini-3*.
		if entry.IsGemini && strings.HasPrefix(strings.ToLower(entry.Model), "gemini-3") && cfgCopy.ThinkingConfig == nil {
			cfgCopy.ThinkingConfig = &genai.ThinkingConfig{
				ThinkingLevel: genai.ThinkingLevelMedium,
			}
		}
		cp.Config = &cfgCopy
	}
	return &cp
}

func (m *MultiLLM) isInCooldown(rt *providerRuntime, now time.Time) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return !rt.cooldownUntil.IsZero() && now.Before(rt.cooldownUntil)
}

func (m *MultiLLM) markSuccess(rt *providerRuntime) {
	rt.successesTotal.Add(1)
	rt.mu.Lock()
	rt.cooldownUntil = time.Time{}
	rt.mu.Unlock()
}

func (m *MultiLLM) markFailure(rt *providerRuntime, kind ProviderErrorKind, cooldown time.Duration) {
	rt.failuresTotal.Add(1)
	now := m.now()
	rt.mu.Lock()
	rt.lastErrorKind = kind
	rt.lastErrorAt = now
	if cooldown > 0 {
		rt.cooldownUntil = now.Add(cooldown)
	}
	rt.mu.Unlock()
}

// Snapshot returns a secret-free view of all primary, emergency, and unconfigured slots.
func (m *MultiLLM) Snapshot() []ProviderStatusSnapshot {
	now := m.now()
	out := make([]ProviderStatusSnapshot, 0, len(m.primaries)+len(m.emergency)+len(m.unconfigured))
	appendRuntime := func(rt *providerRuntime) {
		rt.mu.Lock()
		cdUntil := rt.cooldownUntil
		lastKind := rt.lastErrorKind
		lastAt := rt.lastErrorAt
		rt.mu.Unlock()

		state := "healthy"
		var cdStr string
		var remSec int64
		if !cdUntil.IsZero() && now.Before(cdUntil) {
			state = "cooldown"
			cdStr = cdUntil.UTC().Format(time.RFC3339)
			remSec = max(int64(cdUntil.Sub(now).Seconds())+1, 1)
		}
		item := ProviderStatusSnapshot{
			Name:                     rt.entry.Name,
			Role:                     string(rt.entry.Role),
			Model:                    rt.entry.Model,
			Configured:               true,
			State:                    state,
			CooldownUntil:            cdStr,
			CooldownSecondsRemaining: remSec,
			RequestsTotal:            rt.requestsTotal.Load(),
			SuccessesTotal:           rt.successesTotal.Load(),
			FailuresTotal:            rt.failuresTotal.Load(),
			FailoversFromTotal:       rt.failoversFromTotal.Load(),
			LastErrorKind:            string(lastKind),
		}
		if !lastAt.IsZero() {
			item.LastErrorAt = lastAt.UTC().Format(time.RFC3339)
		}
		out = append(out, item)
	}

	for _, rt := range m.primaries {
		appendRuntime(rt)
	}
	for _, rt := range m.emergency {
		appendRuntime(rt)
	}
	out = append(out, m.unconfigured...)
	return out
}

func (m *MultiLLM) computeCooldown(pErr *ProviderError) time.Duration {
	if pErr.RetryAfter > 0 {
		return min(pErr.RetryAfter, 5*time.Minute)
	}
	switch pErr.Kind {
	case ErrKindRateLimit:
		return max(m.defaultCooldown, 30*time.Second)
	case ErrKindHighDemand:
		return min(max(m.defaultCooldown, 30*time.Second), 2*time.Minute)
	case ErrKindAuth, ErrKindModelNotFound:
		return 5 * time.Minute
	case ErrKindTimeout, ErrKindServerError, ErrKindNetwork:
		return min(m.defaultCooldown, 15*time.Second)
	case ErrKindInvalidResponse, ErrKindEmptyResponse, ErrKindBadRequest:
		return min(m.defaultCooldown, 10*time.Second)
	default:
		return min(m.defaultCooldown, 15*time.Second)
	}
}

func (m *MultiLLM) classifyAnyError(provider string, err error) *ProviderError {
	var pErr *ProviderError
	if errors.As(err, &pErr) {
		return pErr
	}
	var apiErr genai.APIError
	if errors.As(err, &apiErr) {
		return classifyProviderHTTPError(provider, apiErr.Code, 0, apiErr.Status+" "+apiErr.Message, m.redactor)
	}
	var apiErrPtr *genai.APIError
	if errors.As(err, &apiErrPtr) && apiErrPtr != nil {
		return classifyProviderHTTPError(provider, apiErrPtr.Code, 0, apiErrPtr.Status+" "+apiErrPtr.Message, m.redactor)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return newProviderError(provider, ErrKindTimeout, 0, 0, "provider request timed out")
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return newProviderError(provider, ErrKindTimeout, 0, 0, m.redactor.RedactString(err.Error()))
		}
		return newProviderError(provider, ErrKindNetwork, 0, 0, m.redactor.RedactString(err.Error()))
	}
	return classifyProviderTextError(provider, 0, 0, err.Error(), m.redactor)
}

func classifyProviderHTTPError(provider string, status int, retryAfter time.Duration, body string, r *coreapi.Redactor) *ProviderError {
	return classifyProviderTextError(provider, status, retryAfter, body, r)
}

func classifyProviderTextError(provider string, status int, retryAfter time.Duration, raw string, r *coreapi.Redactor) *ProviderError {
	if r == nil {
		r = coreapi.NewRedactor()
	}
	safeMsg := r.SanitizeLogSummary(raw)
	if safeMsg == "" {
		safeMsg = http.StatusText(status)
	}
	lower := strings.ToLower(raw)

	switch {
	case status == http.StatusTooManyRequests ||
		containsAny(lower, "rate limit", "rate_limit", "too many requests", "resource_exhausted", "quota exceeded", "quota_exhausted", "tokens per minute", "requests per minute"):
		return newProviderError(provider, ErrKindRateLimit, status, retryAfter, safeMsg)

	case status == http.StatusServiceUnavailable || status == 529 ||
		containsAny(lower, "high demand", "overloaded", "overload", "capacity", "temporarily unavailable", "service_unavailable", "model is busy"):
		return newProviderError(provider, ErrKindHighDemand, status, retryAfter, safeMsg)

	case status == http.StatusUnauthorized || status == http.StatusForbidden ||
		containsAny(lower, "access_token_type_unsupported", "api_key_invalid", "invalid api key", "unauthorized", "permission_denied", "forbidden"):
		return newProviderError(provider, ErrKindAuth, status, retryAfter, safeMsg)

	case status == http.StatusNotFound ||
		containsAny(lower, "model_not_found", "model not found"):
		return newProviderError(provider, ErrKindModelNotFound, status, retryAfter, safeMsg)

	case status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout ||
		containsAny(lower, "timeout", "deadline exceeded", "timed out"):
		return newProviderError(provider, ErrKindTimeout, status, retryAfter, safeMsg)

	case status >= 500 && status <= 599:
		return newProviderError(provider, ErrKindServerError, status, retryAfter, safeMsg)

	case status == http.StatusBadRequest:
		return newProviderError(provider, ErrKindBadRequest, status, retryAfter, safeMsg)

	case containsAny(lower, "connection reset", "eof", "connection refused", "no such host"):
		return newProviderError(provider, ErrKindNetwork, status, retryAfter, safeMsg)

	default:
		return newProviderError(provider, ErrKindUnknown, status, retryAfter, safeMsg)
	}
}

func parseRetryAfter(val string) time.Duration {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return 0
	}
	if secs, err := strconv.Atoi(trimmed); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(trimmed); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

func sortByCooldownExpiry(items []attemptCandidate) {
	sort.SliceStable(items, func(i, j int) bool {
		items[i].rt.mu.Lock()
		ti := items[i].rt.cooldownUntil
		items[i].rt.mu.Unlock()
		items[j].rt.mu.Lock()
		tj := items[j].rt.cooldownUntil
		items[j].rt.mu.Unlock()
		return ti.Before(tj)
	})
}

func getProviderSnapshotFromLLM(llm adkmodel.LLM) []ProviderStatusSnapshot {
	if multi, ok := llm.(*MultiLLM); ok {
		return multi.Snapshot()
	}
	return nil
}
