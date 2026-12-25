package agent

import (
	"context"
	"fmt"

	adkagent "google.golang.org/adk/agent"
	"google.golang.org/adk/agent/llmagent"
	adkmodel "google.golang.org/adk/model"
	"google.golang.org/adk/model/gemini"
	"google.golang.org/adk/runner"
	"google.golang.org/adk/session"
	"google.golang.org/genai"

	"solvio-agent/internal/config"
	"solvio-agent/internal/tools"
)

// ModelFactory builds the adkmodel.LLM backing the singleton KITO agent.
// Production uses DefaultModelFactory (google.golang.org/adk/model/gemini).
// Unit/integration tests may inject a deterministic fake adkmodel.LLM without
// embedding any fake/mock fallback inside production code.
type ModelFactory func(ctx context.Context, cfg config.Config) (adkmodel.LLM, error)

// DefaultModelFactory constructs the real Gemini LLM client via ADK model/gemini.
// Always pins BackendGeminiAPI so stray Vertex/Enterprise env vars cannot hijack routing.
func DefaultModelFactory(ctx context.Context, cfg config.Config) (adkmodel.LLM, error) {
	if cfg.GeminiAPIKey == "" {
		return nil, fmt.Errorf("GEMINI_API_KEY is required to initialize Gemini model")
	}
	if cfg.GeminiModel == "" {
		return nil, fmt.Errorf("GEMINI_MODEL is required to initialize Gemini model")
	}

	clientCfg := &genai.ClientConfig{
		APIKey:  cfg.GeminiAPIKey,
		Backend: genai.BackendGeminiAPI,
	}
	if cfg.GeminiBaseURL != "" {
		clientCfg.HTTPOptions = genai.HTTPOptions{
			BaseURL: cfg.GeminiBaseURL,
		}
	}
	return gemini.NewModel(ctx, cfg.GeminiModel, clientCfg)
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
