package httpapi

import (
	"net/http"
	"strings"

	"solvio-agent/internal/agent"
	"solvio-agent/internal/config"
	"solvio-agent/internal/tools"
)

type metaResponse struct {
	Service       string                         `json:"service"`
	AgentName     string                         `json:"agentName"`
	ADKVersion    string                         `json:"adkVersion"`
	Ready         bool                           `json:"ready"`
	Missing       []string                       `json:"missing"`
	ExecutionMode config.ExecutionMode           `json:"executionMode"`
	AppEnv        string                         `json:"appEnv"`
	Limits        metaLimits                     `json:"limits"`
	Model         metaModel                      `json:"model"`
	Providers     []agent.ProviderStatusSnapshot `json:"providers"`
	CoreBackend   metaCoreBackend                `json:"coreBackend"`
	Metrics       agent.MetricsSnapshot          `json:"metrics"`
	Tools         []tools.ToolMeta               `json:"tools"`
	Deployment    []metaDeploymentTarget         `json:"deploymentTargets"`
}

type metaLimits struct {
	MaxIterations           int `json:"maxIterations"`
	MaxToolCalls            int `json:"maxToolCalls"`
	MaxConcurrency          int `json:"maxConcurrency"`
	RunTimeoutSeconds       int `json:"runTimeoutSeconds"`
	CoreWatchdogSeconds     int `json:"coreWatchdogSeconds"`
	CoreAPITimeoutSeconds   int `json:"coreApiTimeoutSeconds"`
	ShutdownTimeoutSeconds  int `json:"shutdownTimeoutSeconds"`
	HeartbeatIntervalSecond int `json:"heartbeatIntervalSeconds"`
}

type metaModel struct {
	Provider       string  `json:"provider"`
	ModelID        string  `json:"modelId"`
	Configured     bool    `json:"configured"`
	APIKeyPresent  bool    `json:"apiKeyPresent"`
	Temperature    float64 `json:"temperature"`
	CustomEndpoint bool    `json:"customEndpoint"`
}

type metaCoreBackend struct {
	Configured        bool `json:"configured"`
	AgentKeyPresent   bool `json:"agentToCoreKeyPresent"`
	CoreKeyPresent    bool `json:"coreToAgentKeyPresent"`
	AuthMode          string `json:"authMode"`
}

type metaDeploymentTarget struct {
	Target     string `json:"target"`
	Entrypoint string `json:"entrypoint"`
	Async202   bool   `json:"async202Supported"`
	Note       string `json:"note"`
}

func newMetaHandler(
	cfg config.Config,
	metrics *agent.Metrics,
	checkReady func() (bool, []string),
	providerStatus func() []agent.ProviderStatusSnapshot,
) http.HandlerFunc {
	catalog := tools.ToolCatalog()
	targets := []metaDeploymentTarget{
		{
			Target:     "Container (Fly.io / Railway / Cloud Run)",
			Entrypoint: "cmd/agent/main.go",
			Async202:   true,
			Note:       "Primary production target. Supports immediate HTTP 202, detached 180s goroutines, 60s heartbeats, and SIGTERM drain. Use --no-cpu-throttling on Cloud Run.",
		},
		{
			Target:     "Vercel Standalone Go Server",
			Entrypoint: "main.go",
			Async202:   false,
			Note:       "Secondary preview target. Vercel Go has no waitUntil(); async 202 is unsafe on serverless. Use explicit AGENT_EXECUTION_MODE=sync under Fluid Compute (300s/800s max).",
		},
	}

	return func(w http.ResponseWriter, _ *http.Request) {
		ready := false
		missing := cfg.Missing()
		if checkReady != nil {
			ready, missing = checkReady()
		}
		if missing == nil {
			missing = []string{}
		}

		modelLabel := cfg.GeminiModel
		modelConfigured := !isPlaceholder(modelLabel)
		if !modelConfigured {
			switch {
			case cfg.HasGroq():
				modelLabel = cfg.GroqModel
				modelConfigured = true
			case cfg.HasGemini2():
				modelLabel = cfg.EffectiveGeminiModel2()
				modelConfigured = true
			case cfg.HasNvidia():
				modelLabel = cfg.NvidiaModel
				modelConfigured = true
			default:
				modelLabel = "unconfigured"
			}
		}

		providerLabel := "Google Gemini (via ADK model/gemini)"
		if cfg.HasExtraProviders() {
			providerLabel = "MultiLLM rotation (Gemini 1 / Groq / Gemini 2) + emergency NVIDIA NIM"
		}

		var providers []agent.ProviderStatusSnapshot
		if providerStatus != nil {
			providers = providerStatus()
		} else {
			providers = agent.BuildProviderSnapshots(cfg, nil)
		}

		var snap agent.MetricsSnapshot
		if metrics != nil {
			snap = metrics.Snapshot()
		}

		writeJSON(w, http.StatusOK, metaResponse{
			Service:       "solvio-agent",
			AgentName:     "kito",
			ADKVersion:    "google.golang.org/adk v1.11.0",
			Ready:         ready,
			Missing:       missing,
			ExecutionMode: cfg.AgentExecutionMode,
			AppEnv:        cfg.AppEnv,
			Limits: metaLimits{
				MaxIterations:           cfg.AgentMaxIterations,
				MaxToolCalls:            cfg.AgentMaxToolCalls,
				MaxConcurrency:          cfg.AgentMaxConcurrency,
				RunTimeoutSeconds:       int(cfg.AgentRunTimeout.Seconds()),
				CoreWatchdogSeconds:     240,
				CoreAPITimeoutSeconds:   int(cfg.CoreAPITimeout.Seconds()),
				ShutdownTimeoutSeconds:  int(cfg.AgentShutdownTimeout.Seconds()),
				HeartbeatIntervalSecond: 60,
			},
			Model: metaModel{
				Provider:       providerLabel,
				ModelID:        modelLabel,
				Configured:     modelConfigured,
				APIKeyPresent:  cfg.HasAnyProvider(),
				Temperature:    cfg.GeminiTemperature,
				CustomEndpoint: cfg.GeminiBaseURL != "",
			},
			Providers: providers,
			CoreBackend: metaCoreBackend{
				Configured:      cfg.CoreBackendBaseURL != "",
				AgentKeyPresent: !isPlaceholder(cfg.AgentToCoreSecret),
				CoreKeyPresent:  !isPlaceholder(cfg.CoreToAgentSecret),
				AuthMode:        "dual-static-shared-secret",
			},
			Metrics:    snap,
			Tools:      catalog,
			Deployment: targets,
		})
	}
}

func isPlaceholder(s string) bool {
	trimmed := strings.TrimSpace(s)
	return trimmed == "" ||
		strings.EqualFold(trimmed, "replace_me") ||
		strings.EqualFold(trimmed, "configure_model_id")
}
