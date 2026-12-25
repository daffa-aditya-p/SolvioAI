// Package main provides the thin Vercel Standalone Go Server entrypoint
// auto-detected by @vercel/go (supportsResponseStreaming: true).
//
// IMPORTANT: Vercel Go has no waitUntil() API; background goroutines spawned
// after returning HTTP 202 are frozen/terminated. Production async 202 traffic
// MUST run on an always-on container host via cmd/agent/main.go.
// Use Vercel only for read-only status/health checks or with explicit opt-in
// AGENT_EXECUTION_MODE=sync under Fluid Compute (300s Hobby / 800s Pro max).
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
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
		logger.Warn("AGENT_EXECUTION_MODE=async is unsafe on Vercel serverless (no waitUntil); set AGENT_EXECUTION_MODE=sync for previews or deploy cmd/agent/main.go on an always-on container host")
	}

	application, err := app.New(context.Background(), cfg, app.WithLogger(logger))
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

	logger.Info("solvio-agent vercel entrypoint listening", "addr", cfg.Addr(), "config", cfg)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("HTTP server failed", "error", err.Error())
		os.Exit(1)
	}
}
