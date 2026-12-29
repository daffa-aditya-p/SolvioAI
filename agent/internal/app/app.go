package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"solvio-agent/internal/agent"
	"solvio-agent/internal/config"
	"solvio-agent/internal/coreapi"
	"solvio-agent/internal/httpapi"
	"solvio-agent/internal/schemas"
	"solvio-agent/internal/tools"
)

// Application holds the wired composition root shared by cmd/agent/main.go
// and root main.go (Vercel standalone Go server).
type Application struct {
	Config       config.Config
	Handler      http.Handler
	Metrics      *agent.Metrics
	Orchestrator *agent.Orchestrator
	Logger       *slog.Logger

	runnerReady atomic.Bool
}

// Option customizes Application bootstrap (used by integration tests).
type Option func(*options)

type options struct {
	modelFactory      agent.ModelFactory
	logger            *slog.Logger
	heartbeatInterval time.Duration
	retryPolicy       *coreapi.RetryPolicy
}

// WithModelFactory overrides DefaultModelFactory (for offline integration tests).
func WithModelFactory(fn agent.ModelFactory) Option {
	return func(o *options) {
		o.modelFactory = fn
	}
}

// WithLogger injects a custom structured logger.
func WithLogger(logger *slog.Logger) Option {
	return func(o *options) {
		o.logger = logger
	}
}

// WithHeartbeatInterval overrides the orchestrator heartbeat interval.
func WithHeartbeatInterval(d time.Duration) Option {
	return func(o *options) {
		o.heartbeatInterval = d
	}
}

// WithRetryPolicy overrides the coreapi retry policy.
func WithRetryPolicy(p coreapi.RetryPolicy) Option {
	return func(o *options) {
		o.retryPolicy = &p
	}
}

// New constructs the full KITO AI Agent Harness composition root.
// If required secrets/model IDs are still unset/placeholder, the server still
// starts cleanly so /health/live returns 200, /health/ready returns 503 with
// missing variable names, and / serves the read-only ops console without leaking secrets.
func New(rootCtx context.Context, cfg config.Config, opts ...Option) (*Application, error) {
	if rootCtx == nil {
		rootCtx = context.Background()
	}
	var o options
	for _, fn := range opts {
		if fn != nil {
			fn(&o)
		}
	}
	if o.logger == nil {
		o.logger = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
			Level: slog.LevelInfo,
		}))
	}

	metrics := agent.NewMetrics()
	redactor := coreapi.NewRedactor(cfg.ConfiguredSecrets()...)

	app := &Application{
		Config:  cfg,
		Metrics: metrics,
		Logger:  o.logger,
	}

	checkReady := func() (bool, []string) {
		return cfg.IsReady()
	}

	var coreOpts []coreapi.Option
	coreOpts = append(coreOpts, coreapi.WithRedactor(redactor))
	if o.retryPolicy != nil {
		coreOpts = append(coreOpts, coreapi.WithRetryPolicy(*o.retryPolicy))
	}
	coreClient, err := coreapi.NewHTTPClient(cfg, coreOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize coreapi client: %w", err)
	}

	var dispatchFuncs httpapi.DispatchFuncs
	var providerStatus func() []agent.ProviderStatusSnapshot

	if ready, missing := cfg.IsReady(); ready {
		stateRegistry := agent.NewStateRegistry()
		toolRegistry, err := tools.NewRegistry(
			coreClient,
			stateRegistry.Lookup,
			tools.WithLogger(o.logger),
			tools.WithRedactor(redactor),
			tools.WithOnToolCall(metrics.RecordToolCall),
			tools.WithOnReplan(metrics.IncReplanning),
		)
		if err != nil {
			return nil, fmt.Errorf("failed to build tool registry: %w", err)
		}

		guard := agent.NewIterationGuard(
			stateRegistry,
			coreClient,
			redactor,
			o.logger,
			cfg.AgentMaxIterations,
			cfg.AgentMaxToolCalls,
		)

		sharedRunner, activeLLM, err := agent.NewRunner(rootCtx, cfg, o.modelFactory, toolRegistry, guard)
		if err != nil {
			return nil, fmt.Errorf("failed to bootstrap ADK runner: %w", err)
		}
		providerStatus = func() []agent.ProviderStatusSnapshot {
			return agent.BuildProviderSnapshots(cfg, activeLLM)
		}

		orchOpts := []agent.OrchestratorOption{
			agent.WithLogger(o.logger),
			agent.WithRedactor(redactor),
			agent.WithMetrics(metrics),
		}
		if o.heartbeatInterval > 0 {
			orchOpts = append(orchOpts, agent.WithHeartbeatInterval(o.heartbeatInterval))
		}
		orch, err := agent.NewOrchestrator(rootCtx, cfg, coreClient, sharedRunner, stateRegistry, orchOpts...)
		if err != nil {
			return nil, fmt.Errorf("failed to build orchestrator: %w", err)
		}

		app.Orchestrator = orch
		app.runnerReady.Store(true)
		dispatchFuncs = httpapi.DispatchFuncs{
			Async:        orch.DispatchAsync,
			AsyncTracked: orch.DispatchAsyncTracked,
			Sync: func(r *http.Request, runID, caseID string) (bool, schemas.AgentRunStatus) {
				return orch.DispatchSync(r.Context(), runID, caseID)
			},
		}
	} else {
		providerStatus = func() []agent.ProviderStatusSnapshot {
			return agent.BuildProviderSnapshots(cfg, nil)
		}
		o.logger.Warn("starting in unready mode; missing required configuration",
			"missing", missing,
			"executionMode", string(cfg.AgentExecutionMode),
		)
	}

	app.Handler = httpapi.NewHandler(httpapi.Dependencies{
		Config:         cfg,
		Metrics:        metrics,
		Dispatch:       dispatchFuncs,
		CheckReady:     checkReady,
		RunnerReady:    app.runnerReady.Load,
		ProviderStatus: providerStatus,
	})
	return app, nil
}

// Shutdown waits gracefully for active runs to finish within timeout.
func (a *Application) Shutdown(ctx context.Context) error {
	if a.Orchestrator == nil {
		return nil
	}
	return a.Orchestrator.Wait(ctx)
}
