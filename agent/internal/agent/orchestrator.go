package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/semaphore"
	adkagent "google.golang.org/adk/agent"
	"google.golang.org/adk/runner"
	"google.golang.org/genai"

	"solvio-agent/internal/config"
	"solvio-agent/internal/coreapi"
	"solvio-agent/internal/schemas"
)

const (
	defaultHeartbeatInterval = 60 * time.Second
	terminalCallbackTimeout  = 5 * time.Second
)

// OrchestratorOption customizes Orchestrator construction.
type OrchestratorOption func(*Orchestrator)

// WithHeartbeatInterval overrides the periodic RUNNING heartbeat interval (default 60s).
func WithHeartbeatInterval(d time.Duration) OrchestratorOption {
	return func(o *Orchestrator) {
		if d > 0 {
			o.heartbeatInterval = d
		}
	}
}

// WithLogger configures structured logging for run orchestration.
func WithLogger(logger *slog.Logger) OrchestratorOption {
	return func(o *Orchestrator) {
		if logger != nil {
			o.logger = logger
		}
	}
}

// WithRedactor configures secret/PII redaction.
func WithRedactor(redactor *coreapi.Redactor) OrchestratorOption {
	return func(o *Orchestrator) {
		if redactor != nil {
			o.redactor = redactor
		}
	}
}

// WithMetrics attaches an aggregate Metrics collector.
func WithMetrics(metrics *Metrics) OrchestratorOption {
	return func(o *Orchestrator) {
		if metrics != nil {
			o.metrics = metrics
		}
	}
}

// WithIdempotency attaches a shared IdempotencyRegistry.
func WithIdempotency(reg *IdempotencyRegistry) OrchestratorOption {
	return func(o *Orchestrator) {
		if reg != nil {
			o.idempotency = reg
		}
	}
}

// Orchestrator manages dispatch idempotency, bounded concurrency, per-run
// deadlines, RUNNING heartbeats, ADK Runner execution, graceful shutdown, and
// Gap G2-safe terminal callbacks.
type Orchestrator struct {
	cfg               config.Config
	coreClient        coreapi.Client
	runner            *runner.Runner
	stateRegistry     *StateRegistry
	idempotency       *IdempotencyRegistry
	metrics           *Metrics
	sem               *semaphore.Weighted
	rootCtx           context.Context
	wg                sync.WaitGroup
	logger            *slog.Logger
	redactor          *coreapi.Redactor
	heartbeatInterval time.Duration
}

// NewOrchestrator constructs an Orchestrator sharing a singleton ADK Runner.
func NewOrchestrator(
	rootCtx context.Context,
	cfg config.Config,
	coreClient coreapi.Client,
	sharedRunner *runner.Runner,
	stateRegistry *StateRegistry,
	opts ...OrchestratorOption,
) (*Orchestrator, error) {
	if rootCtx == nil {
		rootCtx = context.Background()
	}
	if coreClient == nil {
		return nil, fmt.Errorf("coreapi client must not be nil")
	}
	if sharedRunner == nil {
		return nil, fmt.Errorf("ADK runner must not be nil")
	}
	if stateRegistry == nil {
		return nil, fmt.Errorf("state registry must not be nil")
	}
	concurrency := cfg.AgentMaxConcurrency
	if concurrency < 1 {
		concurrency = 2
	}

	o := &Orchestrator{
		cfg:               cfg,
		coreClient:        coreClient,
		runner:            sharedRunner,
		stateRegistry:     stateRegistry,
		idempotency:       NewIdempotencyRegistry(),
		metrics:           NewMetrics(),
		sem:               semaphore.NewWeighted(int64(concurrency)),
		rootCtx:           rootCtx,
		logger:            slog.Default(),
		redactor:          coreapi.NewRedactor(cfg.ConfiguredSecrets()...),
		heartbeatInterval: defaultHeartbeatInterval,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(o)
		}
	}
	return o, nil
}

// Metrics returns the aggregate metrics tracker attached to this orchestrator.
func (o *Orchestrator) Metrics() *Metrics {
	return o.metrics
}

// DispatchAsync claims runID atomically and spawns one background goroutine.
// Returns alreadyRunning=true (without spawning) if runID was already claimed.
func (o *Orchestrator) DispatchAsync(runID, caseID string) (alreadyRunning bool) {
	alreadyRunning, _ = o.DispatchAsyncTracked(runID, caseID)
	return alreadyRunning
}

// DispatchAsyncTracked behaves identically to DispatchAsync and additionally
// returns a channel closed once the background run finishes (nil when alreadyRunning).
func (o *Orchestrator) DispatchAsyncTracked(runID, caseID string) (alreadyRunning bool, done <-chan struct{}) {
	if !o.idempotency.TryClaim(runID) {
		o.metrics.IncDuplicateSkipped()
		o.logger.Info("duplicate run dispatch ignored", "runId", runID, "caseId", caseID)
		return true, nil
	}

	ch := make(chan struct{})
	o.metrics.IncAcceptedAsync()
	o.wg.Add(1)
	go func() {
		defer close(ch)
		defer o.wg.Done()
		o.Execute(o.rootCtx, runID, caseID)
	}()
	return false, ch
}

// DispatchSync runs synchronously inside reqCtx strictly for opt-in
// AGENT_EXECUTION_MODE=sync serverless previews.
func (o *Orchestrator) DispatchSync(reqCtx context.Context, runID, caseID string) (alreadyRunning bool, status schemas.AgentRunStatus) {
	if !o.idempotency.TryClaim(runID) {
		o.metrics.IncDuplicateSkipped()
		if existing, ok := o.idempotency.GetStatus(runID); ok {
			return true, existing
		}
		return true, schemas.AgentRunStatusRunning
	}

	o.metrics.IncAcceptedSync()
	o.wg.Add(1)
	defer o.wg.Done()

	execCtx := reqCtx
	if execCtx == nil {
		execCtx = o.rootCtx
	}
	finalStatus := o.Execute(execCtx, runID, caseID)
	return false, finalStatus
}

// Wait blocks until all in-flight runs finish or timeoutCtx expires.
func (o *Orchestrator) Wait(timeoutCtx context.Context) error {
	done := make(chan struct{})
	go func() {
		o.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-timeoutCtx.Done():
		return timeoutCtx.Err()
	}
}

// Execute runs a single case investigation end-to-end inside a bounded context.
func (o *Orchestrator) Execute(baseCtx context.Context, runID, caseID string) schemas.AgentRunStatus {
	runCtx, cancel := context.WithTimeout(baseCtx, o.cfg.AgentRunTimeout)
	defer cancel()
	runCtx = coreapi.WithRequestID(runCtx, uuid.NewString())
	runCtx = WithRunLLMState(runCtx)

	o.metrics.IncActiveRun()
	defer o.metrics.DecActiveRun()

	st := NewRunState(runID, caseID, time.Now().UTC())
	o.stateRegistry.Put(st)
	defer o.stateRegistry.Delete(runID)

	// Acquire bounded concurrency slot (in-memory wait, never durable queue).
	if err := o.sem.Acquire(runCtx, 1); err != nil {
		status, code, msg := classifyAbort(baseCtx, runCtx, err, "Run timed out waiting for execution slot.")
		o.finalizeFallback(baseCtx, runID, st, status, code, msg)
		return o.recordTerminal(runID, status)
	}
	defer o.sem.Release(1)

	// Transition QUEUED -> RUNNING promptly so Core populates startedAt and refreshes lastActivityAt.
	if _, err := o.coreClient.UpdateAgentRunStatus(runCtx, runID, schemas.AgentRunStatusUpdate{
		Status: schemas.AgentRunStatusRunning,
	}); err != nil {
		var sc *coreapi.StateConflictError
		var ce *coreapi.ContractError
		if errors.As(err, &sc) || (errors.As(err, &ce) && ce.Code == string(schemas.ErrCodeInvalidStateTransition)) {
			o.logger.Warn("run cannot transition to RUNNING; stopping without overwriting Core",
				"runId", runID,
				"caseId", caseID,
				"error", o.redactor.RedactString(err.Error()),
			)
			return o.recordTerminal(runID, schemas.AgentRunStatusFailed)
		}
		status, code, msg := classifyError(baseCtx, runCtx, err, o.redactor)
		o.finalizeFallback(baseCtx, runID, st, status, code, msg)
		return o.recordTerminal(runID, status)
	}

	// Best-effort RUN_STARTED timeline event tagged with runId for frontend reload discovery.
	if _, err := o.coreClient.RecordAgentEvent(runCtx, runID, NewRunStartedEvent(runID, caseID)); err != nil {
		o.logger.Warn("failed to record RUN_STARTED event",
			"runId", runID,
			"error", o.redactor.RedactString(err.Error()),
		)
	}

	// Start periodic RUNNING -> RUNNING heartbeat to stay safely under Core's 240s watchdog.
	hbCtx, hbCancel := context.WithCancel(runCtx)
	hbDone := make(chan struct{})
	go o.heartbeatLoop(hbCtx, runID, st, hbDone)

	prompt := genai.NewContentFromText(BuildInitialPrompt(runID, caseID), genai.RoleUser)
	var runErr error
	for ev, err := range o.runner.Run(
		runCtx,
		o.cfg.AgentUserID,
		runID,
		prompt,
		adkagent.RunConfig{StreamingMode: adkagent.StreamingModeNone},
	) {
		if err != nil {
			runErr = err
			break
		}
		if mapped := MapADKEvent(runID, ev, o.redactor); mapped != nil {
			if _, evErr := o.coreClient.RecordAgentEvent(runCtx, runID, *mapped); evErr != nil {
				o.logger.Warn("failed to record mapped ADK diagnostic event",
					"runId", runID,
					"error", o.redactor.RedactString(evErr.Error()),
				)
			}
		}
	}

	// Stop heartbeat synchronously BEFORE any terminal callback so it can never race.
	hbCancel()
	<-hbDone

	// Respect already-committed terminal tool outcomes (Gap G2: never overwrite COMPLETED or NEEDS_INPUT).
	if st.HasTerminalOutcome() {
		finalStatus := st.GetTerminalStatus()
		turns, toolCalls, replans := st.SnapshotCounters()
		o.logger.Info("agent run finished with committed terminal outcome",
			"runId", runID,
			"caseId", caseID,
			"status", string(finalStatus),
			"modelTurns", turns,
			"toolCalls", toolCalls,
			"replanningCount", replans,
		)
		return o.recordTerminal(runID, finalStatus)
	}

	// No terminal tool committed; classify fallback outcome strictly.
	var (
		status schemas.AgentRunStatus
		code   string
		msg    string
	)
	if fatalStatus, fatalCode, fatalMsg, hasFatal := st.GetFatalError(); hasFatal {
		status = fatalStatus
		code = fatalCode
		msg = fatalMsg
	} else if runErr != nil {
		status, code, msg = classifyError(baseCtx, runCtx, runErr, o.redactor)
	} else if st.getAbortErr() != nil {
		status, code, msg = classifyError(baseCtx, runCtx, st.getAbortErr(), o.redactor)
	} else {
		status = schemas.AgentRunStatusNeedsManualReview
		code = "INCOMPLETE_INVESTIGATION"
		msg = "Investigation ended without submitting a proposal or requesting additional evidence; manual review required."
	}

	o.finalizeFallback(baseCtx, runID, st, status, code, msg)
	turns, toolCalls, replans := st.SnapshotCounters()
	o.logger.Info("agent run finalized with fallback outcome",
		"runId", runID,
		"caseId", caseID,
		"status", string(status),
		"failureCode", code,
		"modelTurns", turns,
		"toolCalls", toolCalls,
		"replanningCount", replans,
	)
	return o.recordTerminal(runID, status)
}

func (o *Orchestrator) heartbeatLoop(ctx context.Context, runID string, st *RunState, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(o.heartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if st.HasTerminalOutcome() {
				return
			}
			hbReqCtx, cancel := context.WithTimeout(ctx, min(o.cfg.CoreAPITimeout, 5*time.Second))
			_, err := o.coreClient.UpdateAgentRunStatus(hbReqCtx, runID, schemas.AgentRunStatusUpdate{
				Status: schemas.AgentRunStatusRunning,
			})
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				var sc *coreapi.StateConflictError
				var ce *coreapi.ContractError
				if errors.As(err, &sc) || (errors.As(err, &ce) && ce.Code == string(schemas.ErrCodeInvalidStateTransition)) {
					return
				}
				o.logger.Warn("heartbeat RUNNING callback failed",
					"runId", runID,
					"error", o.redactor.RedactString(err.Error()),
				)
			}
		}
	}
}

func (o *Orchestrator) finalizeFallback(baseCtx context.Context, runID string, st *RunState, status schemas.AgentRunStatus, code, msg string) {
	if st.HasTerminalOutcome() {
		return
	}
	cleanCode := o.redactor.RedactString(code)
	cleanMsg := o.redactor.RedactString(msg)
	st.MarkTerminalStatus(status, cleanCode, cleanMsg)

	cbCtx, cancel := context.WithTimeout(context.WithoutCancel(baseCtx), terminalCallbackTimeout)
	defer cancel()
	cbCtx = coreapi.WithRequestID(cbCtx, uuid.NewString())

	var codePtr, msgPtr *string
	if cleanCode != "" {
		codePtr = &cleanCode
	}
	if cleanMsg != "" {
		msgPtr = &cleanMsg
	}

	if _, err := o.coreClient.UpdateAgentRunStatus(cbCtx, runID, schemas.AgentRunStatusUpdate{
		Status:         status,
		FailureCode:    codePtr,
		FailureMessage: msgPtr,
	}); err != nil {
		o.logger.Warn("failed to send terminal fallback status callback",
			"runId", runID,
			"targetStatus", string(status),
			"failureCode", cleanCode,
			"error", o.redactor.RedactString(err.Error()),
		)
	}

	if _, err := o.coreClient.RecordAgentEvent(cbCtx, runID, NewRunStatusChangedEvent(runID, status, codePtr, msgPtr, o.redactor)); err != nil {
		o.logger.Warn("failed to send terminal RUN_STATUS_CHANGED event",
			"runId", runID,
			"targetStatus", string(status),
			"error", o.redactor.RedactString(err.Error()),
		)
	}
}

func (o *Orchestrator) recordTerminal(runID string, status schemas.AgentRunStatus) schemas.AgentRunStatus {
	o.idempotency.SetStatus(runID, status)
	o.metrics.RecordOutcome(status)
	return status
}

func classifyAbort(baseCtx, runCtx context.Context, err error, timeoutMsg string) (schemas.AgentRunStatus, string, string) {
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return schemas.AgentRunStatusFailed, "RUN_TIMEOUT", timeoutMsg
	}
	if errors.Is(baseCtx.Err(), context.Canceled) || errors.Is(runCtx.Err(), context.Canceled) {
		return schemas.AgentRunStatusFailed, "RUN_CANCELLED", "Agent run was cancelled during shutdown."
	}
	return schemas.AgentRunStatusFailed, "CORE_API_ERROR", "Unable to acquire execution capacity."
}

func classifyError(baseCtx, runCtx context.Context, err error, r *coreapi.Redactor) (schemas.AgentRunStatus, string, string) {
	if errors.Is(err, ErrIterationLimit) || errors.Is(err, ErrToolCallLimit) {
		return schemas.AgentRunStatusNeedsManualReview, "ITERATION_LIMIT_EXCEEDED", "Investigation reached maximum bounded steps without submitting a proposal; manual review required."
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return schemas.AgentRunStatusFailed, "RUN_TIMEOUT", "Agent run exceeded the maximum execution deadline."
	}
	if errors.Is(baseCtx.Err(), context.Canceled) || errors.Is(runCtx.Err(), context.Canceled) {
		return schemas.AgentRunStatusFailed, "RUN_CANCELLED", "Agent run was cancelled during shutdown."
	}
	var ce *coreapi.ContractError
	if errors.As(err, &ce) {
		return schemas.AgentRunStatusFailed, firstNonEmpty(ce.Code, "CONTRACT_ERROR"), r.RedactString(ce.Message)
	}
	var te *coreapi.TransientError
	if errors.As(err, &te) {
		return schemas.AgentRunStatusFailed, "CORE_API_ERROR", "Core Backend remained unavailable after transient retries."
	}
	var be *coreapi.BusinessRejectError
	if errors.As(err, &be) {
		if be.Code == string(schemas.ErrCodeNotFound) {
			return schemas.AgentRunStatusNeedsManualReview, be.Code, r.RedactString(be.Message)
		}
		return schemas.AgentRunStatusFailed, firstNonEmpty(be.Code, "BUSINESS_ERROR"), r.RedactString(be.Message)
	}
	return schemas.AgentRunStatusFailed, "MODEL_ERROR", r.RedactString(fmt.Sprintf("Model or runtime error: %s", err.Error()))
}
