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

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	application, err := app.New(rootCtx, cfg, app.WithLogger(logger))
	if err != nil {
		logger.Error("failed to initialize application", "error", err.Error())
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           application.Handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		// In opt-in sync mode, responses wait up to AgentRunTimeout + 15s grace.
		WriteTimeout: maxWriteTimeout(cfg),
		IdleTimeout:  60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("solvio-agent listening",
			"addr", cfg.Addr(),
			"config", cfg,
		)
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
		logger.Info("shutdown signal received; draining active runs",
			"timeout", cfg.AgentShutdownTimeout.String(),
		)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.AgentShutdownTimeout)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Warn("HTTP server shutdown error", "error", err.Error())
		}
		if err := application.Shutdown(shutdownCtx); err != nil {
			logger.Warn("timed out waiting for active agent runs", "error", err.Error())
		}
		logger.Info("solvio-agent shutdown complete")
	}
}

func maxWriteTimeout(cfg config.Config) time.Duration {
	if cfg.AgentExecutionMode == config.ExecutionModeSync {
		return cfg.AgentRunTimeout + 15*time.Second
	}
	return 30 * time.Second
}
