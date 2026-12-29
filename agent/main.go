// Package main provides the thin Vercel Standalone Go Server entrypoint
// auto-detected by @vercel/go (supportsResponseStreaming: true).
//
// IMPORTANT: Vercel Go has no waitUntil() API; background goroutines spawned
// after returning HTTP 202 are frozen/terminated. Production async 202 traffic
// MUST run on an always-on container host (Cloud Run with --no-cpu-throttling,
// Fly.io, Railway, or VPS) via cmd/agent/main.go.
// Use Vercel only for the read-only ops console/health checks or with explicit
// AGENT_EXECUTION_MODE=sync for direct preview testing under Fluid Compute.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"solvio-agent/internal/app"
	"solvio-agent/internal/config"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid configuration", "error", err.Error())
		os.Exit(1)
	}
	if cfg.AgentExecutionMode == config.ExecutionModeAsync && os.Getenv("VERCEL") == "1" {
		logger.Warn("AGENT_EXECUTION_MODE=async is unsafe on Vercel serverless (no waitUntil); set AGENT_EXECUTION_MODE=sync for previews or deploy cmd/agent/main.go on Cloud Run (--no-cpu-throttling) / Fly.io / Railway")
	}

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	application, err := app.New(rootCtx, cfg, app.WithLogger(logger))
	if err != nil {
		logger.Error("failed to initialize application", "error", err.Error())
		os.Exit(1)
	}

	writeTimeout := 30 * time.Second
	if cfg.AgentExecutionMode == config.ExecutionModeSync {
		writeTimeout = cfg.AgentRunTimeout + 15*time.Second
	}

	srv := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           application.Handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("solvio-agent vercel entrypoint listening", "addr", cfg.Addr(), "config", cfg)
		if listenErr := srv.ListenAndServe(); listenErr != nil && !errors.Is(listenErr, http.ErrServerClosed) {
			errCh <- listenErr
		}
		close(errCh)
	}()

	select {
	case listenErr := <-errCh:
		if listenErr != nil {
			logger.Error("HTTP server failed", "error", listenErr.Error())
			os.Exit(1)
		}
	case <-rootCtx.Done():
		logger.Info("shutdown signal received; draining active requests", "timeout", cfg.AgentShutdownTimeout.String())
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.AgentShutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Warn("HTTP server shutdown error", "error", err.Error())
		}
		if err := application.Shutdown(shutdownCtx); err != nil {
			logger.Warn("timed out waiting for active agent runs", "error", err.Error())
		}
	}
}
