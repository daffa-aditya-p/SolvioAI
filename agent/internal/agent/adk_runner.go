package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	adkagent "google.golang.org/adk/agent"
	"google.golang.org/adk/agent/llmagent"
	adkmodel "google.golang.org/adk/model"
	"google.golang.org/adk/model/gemini"
	"google.golang.org/adk/runner"
	"google.golang.org/adk/session"
	"google.golang.org/genai"

	"solvio-agent/internal/config"
	"solvio-agent/internal/coreapi"
	"solvio-agent/internal/tools"
)

// ModelFactory builds the adkmodel.LLM backing the singleton KITO agent.
// Production uses DefaultModelFactory (MultiLLM across Gemini 1, Groq, Gemini 2,
// and emergency NVIDIA NIM). Unit/integration tests may inject a deterministic
// fake adkmodel.LLM without embedding any fake/mock fallback inside production code.
type ModelFactory func(ctx context.Context, cfg config.Config) (adkmodel.LLM, error)

// DefaultModelFactory constructs the LLM client.
// When only GEMINI_API_KEY + non-gemini-3 model are configured, it returns ADK
// model/gemini directly for minimal overhead. Otherwise it constructs MultiLLM
// rotating primaries [gemini-1, groq, gemini-2] with emergency-only [nvidia-nim].
// Always pins BackendGeminiAPI so stray Vertex/Enterprise env vars cannot hijack routing.
func DefaultModelFactory(ctx context.Context, cfg config.Config) (adkmodel.LLM, error) {
	if !cfg.HasAnyProvider() {
		return nil, fmt.Errorf("at least one LLM provider API key must be configured (GEMINI_API_KEY, GROQ_API_KEY, GEMINI_API_KEY_2, or NVIDIA_API_KEY)")
	}

	if cfg.HasGemini1() && !cfg.HasExtraProviders() && !strings.HasPrefix(strings.ToLower(cfg.GeminiModel), "gemini-3") {
		return newGeminiModel(ctx, cfg.GeminiAPIKey, cfg.GeminiModel, cfg.GeminiBaseURL)
	}

	redactor := coreapi.NewRedactor(cfg.ConfiguredSecrets()...)
	var primaries []ProviderEntry
	var emergency []ProviderEntry
	var unconfigured []ProviderStatusSnapshot

	if cfg.HasGemini1() {
		m, err := newGeminiModel(ctx, cfg.GeminiAPIKey, cfg.GeminiModel, cfg.GeminiBaseURL)
		if err != nil {
			return nil, fmt.Errorf("init gemini-1: %w", err)
		}
		primaries = append(primaries, ProviderEntry{
			Name:     "gemini-1",
			Model:    cfg.GeminiModel,
			Role:     ProviderRolePrimary,
			LLM:      m,
			IsGemini: true,
		})
	} else {
		unconfigured = append(unconfigured, unconfiguredProviderSnapshot("gemini-1", ProviderRolePrimary, cfg.GeminiModel))
	}

	if cfg.HasGroq() {
		m, err := NewOpenAICompatLLM(OpenAICompatConfig{
			Name:                   "groq",
			Model:                  cfg.GroqModel,
			APIKey:                 cfg.GroqAPIKey,
			Endpoint:               cfg.GroqBaseURL,
			Temperature:            cfg.GeminiTemperature,
			TopP:                   0.95,
			MaxTokens:              2048,
			UseMaxCompletionTokens: true,
			ExtraBody: map[string]any{
				"reasoning_effort": "default",
			},
			Redactor: redactor,
		})
		if err != nil {
			return nil, fmt.Errorf("init groq: %w", err)
		}
		primaries = append(primaries, ProviderEntry{
			Name:  "groq",
			Model: cfg.GroqModel,
			Role:  ProviderRolePrimary,
			LLM:   m,
		})
	} else {
		unconfigured = append(unconfigured, unconfiguredProviderSnapshot("groq", ProviderRolePrimary, cfg.GroqModel))
	}

	if cfg.HasGemini2() {
		model2 := cfg.EffectiveGeminiModel2()
		m, err := newGeminiModel(ctx, cfg.GeminiAPIKey2, model2, cfg.GeminiBaseURL)
		if err != nil {
			return nil, fmt.Errorf("init gemini-2: %w", err)
		}
		primaries = append(primaries, ProviderEntry{
			Name:     "gemini-2",
			Model:    model2,
			Role:     ProviderRolePrimary,
			LLM:      m,
			IsGemini: true,
		})
	} else {
		unconfigured = append(unconfigured, unconfiguredProviderSnapshot("gemini-2", ProviderRolePrimary, cfg.EffectiveGeminiModel2()))
	}

	if cfg.HasNvidia() {
		m, err := NewOpenAICompatLLM(OpenAICompatConfig{
			Name:                   "nvidia-nim",
			Model:                  cfg.NvidiaModel,
			APIKey:                 cfg.NvidiaAPIKey,
			Endpoint:               cfg.NvidiaBaseURL,
			Temperature:            cfg.GeminiTemperature,
			TopP:                   0.95,
			MaxTokens:              8192,
			UseMaxCompletionTokens: false,
			ExtraBody: map[string]any{
				"reasoning_budget": 4096,
				"chat_template_kwargs": map[string]any{
					"enable_thinking": true,
				},
			},
			Redactor: redactor,
		})
		if err != nil {
			return nil, fmt.Errorf("init nvidia-nim: %w", err)
		}
		emergency = append(emergency, ProviderEntry{
			Name:  "nvidia-nim",
			Model: cfg.NvidiaModel,
			Role:  ProviderRoleEmergency,
			LLM:   m,
		})
	} else {
		unconfigured = append(unconfigured, unconfiguredProviderSnapshot("nvidia-nim", ProviderRoleEmergency, cfg.NvidiaModel))
	}

	return NewMultiLLM(MultiLLMConfig{
		Primaries:       primaries,
		Emergency:       emergency,
		Unconfigured:    unconfigured,
		ProviderTimeout: cfg.LLMProviderTimeout,
		DefaultCooldown: cfg.LLMCooldown,
		Redactor:        redactor,
		Logger:          slog.Default(),
	})
}

func newGeminiModel(ctx context.Context, apiKey, modelID, baseURL string) (adkmodel.LLM, error) {
	clientCfg := &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
	}
	if baseURL != "" {
		clientCfg.HTTPOptions = genai.HTTPOptions{
			BaseURL: baseURL,
		}
	}
	return gemini.NewModel(ctx, modelID, clientCfg)
}

func unconfiguredProviderSnapshot(name string, role ProviderRole, modelID string) ProviderStatusSnapshot {
	label := strings.TrimSpace(modelID)
	if label == "" || strings.EqualFold(label, "configure_model_id") {
		label = "unconfigured"
	}
	return ProviderStatusSnapshot{
		Name:       name,
		Role:       string(role),
		Model:      label,
		Configured: false,
		State:      "unconfigured",
	}
}

// BuildProviderSnapshots returns live MultiLLM metrics when active, or static
// config-derived provider slots when unready or running a single direct LLM.
func BuildProviderSnapshots(cfg config.Config, llm adkmodel.LLM) []ProviderStatusSnapshot {
	if snap := getProviderSnapshotFromLLM(llm); len(snap) > 0 {
		return snap
	}
	slot := func(name string, role ProviderRole, configured bool, modelID string) ProviderStatusSnapshot {
		if !configured {
			return unconfiguredProviderSnapshot(name, role, modelID)
		}
		return ProviderStatusSnapshot{
			Name:       name,
			Role:       string(role),
			Model:      modelID,
			Configured: true,
			State:      "healthy",
		}
	}
	return []ProviderStatusSnapshot{
		slot("gemini-1", ProviderRolePrimary, cfg.HasGemini1(), cfg.GeminiModel),
		slot("groq", ProviderRolePrimary, cfg.HasGroq(), cfg.GroqModel),
		slot("gemini-2", ProviderRolePrimary, cfg.HasGemini2(), cfg.EffectiveGeminiModel2()),
		slot("nvidia-nim", ProviderRoleEmergency, cfg.HasNvidia(), cfg.NvidiaModel),
	}
}

// NewRunner bootstraps the single bounded KITO llmagent and shared ADK Runner
// once per process (AI-AGENT-TECH-SPEC.md §3.3 & §7.1).
func NewRunner(
	ctx context.Context,
	cfg config.Config,
	modelFactory ModelFactory,
	toolRegistry *tools.Registry,
	guard *IterationGuard,
) (*runner.Runner, adkmodel.LLM, error) {
	if modelFactory == nil {
		modelFactory = DefaultModelFactory
	}
	if toolRegistry == nil {
		return nil, nil, fmt.Errorf("tool registry must not be nil")
	}
	if guard == nil {
		return nil, nil, fmt.Errorf("iteration guard must not be nil")
	}

	llm, err := modelFactory(ctx, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to initialize LLM model: %w", err)
	}

	rootAgent, err := llmagent.New(llmagent.Config{
		Name:        "kito",
		Description: "Investigates furniture component after-sales cases and proposes safe resolutions.",
		Model:       llm,
		InstructionProvider: func(_ adkagent.ReadonlyContext) (string, error) {
			return SystemInstruction, nil
		},
		Tools:                  toolRegistry.ADKTools(),
		BeforeModelCallbacks:   []llmagent.BeforeModelCallback{guard.BeforeModel},
		BeforeToolCallbacks:    []llmagent.BeforeToolCallback{guard.BeforeTool},
		DisallowTransferToParent: true,
		DisallowTransferToPeers:  true,
		GenerateContentConfig: &genai.GenerateContentConfig{
			Temperature: genai.Ptr(float32(cfg.GeminiTemperature)),
		},
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to build KITO llmagent: %w", err)
	}

	sessionService := session.InMemoryService()
	sharedRunner, err := runner.New(runner.Config{
		AppName:           cfg.ADKAppName,
		Agent:             rootAgent,
		SessionService:    sessionService,
		AutoCreateSession: true,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to build ADK runner: %w", err)
	}

	return sharedRunner, llm, nil
}
