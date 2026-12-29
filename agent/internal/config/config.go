package config

import (
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// ExecutionMode controls whether dispatch requests run asynchronously in a
// background goroutine (default, spec-compliant) or synchronously inline
// within the HTTP request lifecycle (opt-in strictly for serverless previews).
type ExecutionMode string

const (
	ExecutionModeAsync ExecutionMode = "async"
	ExecutionModeSync  ExecutionMode = "sync"
)

const (
	defaultAppEnv                      = "development"
	defaultHost                        = "0.0.0.0"
	defaultPort                        = 8000
	defaultGeminiTemperature           = 0.2
	defaultADKAppName                  = "solvio-agent"
	defaultAgentUserID                 = "solvio-agent-service"
	defaultCoreBackendBaseURL          = "http://localhost:3000"
	defaultCoreAPITimeoutSeconds       = 10
	defaultCoreAPIConnectSeconds       = 3
	defaultCoreAPIResponseHeaderSec    = 7
	defaultAgentMaxIterations          = 12
	defaultAgentMaxToolCalls           = 24
	defaultAgentRunTimeoutSeconds      = 180
	defaultAgentMaxConcurrency         = 2
	defaultAgentShutdownTimeoutSeconds = 10
	defaultAgentExecutionMode          = ExecutionModeAsync

	defaultGeminiModel2             = "gemini-3.5-flash-lite"
	defaultGroqModel                = "qwen/qwen3.8-27b"
	defaultGroqBaseURL              = "https://api.groq.com/openai/v1/chat/completions"
	defaultNvidiaModel              = "nvidia/nemotron-3.5-lightning-30b-a3b"
	defaultNvidiaBaseURL            = "https://integrate.api.nvidia.com/v1/chat/completions"
	defaultLLMProviderTimeoutSecond   = 25
	defaultLLMCooldownSecond          = 30
	defaultAgentHoldKeepaliveSeconds  = 10

	maxDurationSeconds = math.MaxInt64 / int64(time.Second)
)

// Config holds validated runtime configuration for the KITO AI Agent Harness.
// Secret fields are masked in String() and LogValue().
type Config struct {
	AppEnv string
	Host   string
	Port   int

	GeminiAPIKey      string
	GeminiModel       string
	GeminiAPIKey2     string
	GeminiModel2      string
	GeminiTemperature float64
	GeminiBaseURL     string

	GroqAPIKey  string
	GroqModel   string
	GroqBaseURL string

	NvidiaAPIKey  string
	NvidiaModel   string
	NvidiaBaseURL string

	LLMProviderTimeout time.Duration
	LLMCooldown        time.Duration

	ADKAppName  string
	AgentUserID string

	CoreBackendBaseURL string
	AgentToCoreSecret  string
	CoreToAgentSecret  string

	CoreAPITimeout               time.Duration
	CoreAPIConnectTimeout        time.Duration
	CoreAPIResponseHeaderTimeout time.Duration

	AgentMaxIterations   int
	AgentMaxToolCalls    int
	AgentRunTimeout      time.Duration
	AgentMaxConcurrency  int
	AgentShutdownTimeout time.Duration
	AgentExecutionMode   ExecutionMode
	AgentHoldStream      bool
	AgentHoldKeepalive   time.Duration
}

// Load parses and validates configuration from the process environment.
func Load() (Config, error) {
	return LoadFrom(os.LookupEnv)
}

// LoadFrom parses and validates configuration using the supplied lookup function.
// Unset or whitespace-only values receive spec defaults; non-empty invalid values
// always return a descriptive error without echoing secret contents.
func LoadFrom(lookup func(string) (string, bool)) (Config, error) {
	if lookup == nil {
		return Config{}, fmt.Errorf("config lookup function must not be nil")
	}

	var cfg Config
	var err error

	cfg.AppEnv = lookupString(lookup, "APP_ENV", defaultAppEnv)
	cfg.Host = lookupString(lookup, "HOST", defaultHost)
	cfg.ADKAppName = lookupString(lookup, "ADK_APP_NAME", defaultADKAppName)
	cfg.AgentUserID = lookupString(lookup, "AGENT_USER_ID", defaultAgentUserID)

	cfg.GeminiAPIKey = lookupString(lookup, "GEMINI_API_KEY", "")
	cfg.GeminiModel = lookupString(lookup, "GEMINI_MODEL", "")
	cfg.GeminiAPIKey2 = lookupString(lookup, "GEMINI_API_KEY_2", "")
	cfg.GeminiModel2 = lookupString(lookup, "GEMINI_MODEL_2", "")
	cfg.GroqAPIKey = lookupString(lookup, "GROQ_API_KEY", "")
	cfg.GroqModel = lookupString(lookup, "GROQ_MODEL", defaultGroqModel)
	cfg.NvidiaAPIKey = lookupString(lookup, "NVIDIA_API_KEY", "")
	cfg.NvidiaModel = lookupString(lookup, "NVIDIA_MODEL", defaultNvidiaModel)
	cfg.AgentToCoreSecret = lookupString(lookup, "AGENT_TO_CORE_SHARED_SECRET", "")
	cfg.CoreToAgentSecret = lookupString(lookup, "CORE_TO_AGENT_SHARED_SECRET", "")

	cfg.Port, err = lookupInt(lookup, "PORT", defaultPort)
	if err != nil {
		return Config{}, err
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return Config{}, fmt.Errorf("PORT must be between 1 and 65535, got %d", cfg.Port)
	}

	cfg.GeminiTemperature, err = lookupFloat64(lookup, "GEMINI_TEMPERATURE", defaultGeminiTemperature)
	if err != nil {
		return Config{}, err
	}
	if math.IsNaN(cfg.GeminiTemperature) || math.IsInf(cfg.GeminiTemperature, 0) || cfg.GeminiTemperature < 0 || cfg.GeminiTemperature > 2 {
		return Config{}, fmt.Errorf("GEMINI_TEMPERATURE must be a finite number in [0, 2]")
	}

	rawCoreURL := lookupString(lookup, "CORE_BACKEND_BASE_URL", defaultCoreBackendBaseURL)
	cfg.CoreBackendBaseURL, err = validateHTTPBaseURL("CORE_BACKEND_BASE_URL", rawCoreURL)
	if err != nil {
		return Config{}, err
	}

	rawGeminiBaseURL := lookupString(lookup, "GEMINI_BASE_URL", "")
	if rawGeminiBaseURL != "" {
		cfg.GeminiBaseURL, err = validateHTTPBaseURL("GEMINI_BASE_URL", rawGeminiBaseURL)
		if err != nil {
			return Config{}, err
		}
	}

	rawGroqBaseURL := lookupString(lookup, "GROQ_BASE_URL", defaultGroqBaseURL)
	cfg.GroqBaseURL, err = validateHTTPBaseURL("GROQ_BASE_URL", rawGroqBaseURL)
	if err != nil {
		return Config{}, err
	}

	rawNvidiaBaseURL := lookupString(lookup, "NVIDIA_BASE_URL", defaultNvidiaBaseURL)
	cfg.NvidiaBaseURL, err = validateHTTPBaseURL("NVIDIA_BASE_URL", rawNvidiaBaseURL)
	if err != nil {
		return Config{}, err
	}

	cfg.LLMProviderTimeout, err = lookupPositiveSeconds(lookup, "LLM_PROVIDER_TIMEOUT_SECONDS", defaultLLMProviderTimeoutSecond)
	if err != nil {
		return Config{}, err
	}
	cfg.LLMCooldown, err = lookupPositiveSeconds(lookup, "LLM_COOLDOWN_SECONDS", defaultLLMCooldownSecond)
	if err != nil {
		return Config{}, err
	}

	cfg.CoreAPITimeout, err = lookupPositiveSeconds(lookup, "CORE_API_TIMEOUT_SECONDS", defaultCoreAPITimeoutSeconds)
	if err != nil {
		return Config{}, err
	}
	cfg.CoreAPIConnectTimeout, err = lookupPositiveSeconds(lookup, "CORE_API_CONNECT_TIMEOUT_SECONDS", defaultCoreAPIConnectSeconds)
	if err != nil {
		return Config{}, err
	}
	cfg.CoreAPIResponseHeaderTimeout, err = lookupPositiveSeconds(lookup, "CORE_API_RESPONSE_HEADER_TIMEOUT_SECONDS", defaultCoreAPIResponseHeaderSec)
	if err != nil {
		return Config{}, err
	}
	if cfg.CoreAPIConnectTimeout > cfg.CoreAPITimeout {
		return Config{}, fmt.Errorf("CORE_API_CONNECT_TIMEOUT_SECONDS (%s) must not exceed CORE_API_TIMEOUT_SECONDS (%s)", cfg.CoreAPIConnectTimeout, cfg.CoreAPITimeout)
	}
	if cfg.CoreAPIResponseHeaderTimeout > cfg.CoreAPITimeout {
		return Config{}, fmt.Errorf("CORE_API_RESPONSE_HEADER_TIMEOUT_SECONDS (%s) must not exceed CORE_API_TIMEOUT_SECONDS (%s)", cfg.CoreAPIResponseHeaderTimeout, cfg.CoreAPITimeout)
	}

	cfg.AgentMaxIterations, err = lookupInt(lookup, "AGENT_MAX_ITERATIONS", defaultAgentMaxIterations)
	if err != nil {
		return Config{}, err
	}
	if cfg.AgentMaxIterations < 1 {
		return Config{}, fmt.Errorf("AGENT_MAX_ITERATIONS must be >= 1, got %d", cfg.AgentMaxIterations)
	}

	cfg.AgentMaxToolCalls, err = lookupInt(lookup, "AGENT_MAX_TOOL_CALLS", defaultAgentMaxToolCalls)
	if err != nil {
		return Config{}, err
	}
	if cfg.AgentMaxToolCalls < 1 {
		return Config{}, fmt.Errorf("AGENT_MAX_TOOL_CALLS must be >= 1, got %d", cfg.AgentMaxToolCalls)
	}
	if cfg.AgentMaxToolCalls < cfg.AgentMaxIterations {
		return Config{}, fmt.Errorf("AGENT_MAX_TOOL_CALLS (%d) must be >= AGENT_MAX_ITERATIONS (%d)", cfg.AgentMaxToolCalls, cfg.AgentMaxIterations)
	}

	cfg.AgentRunTimeout, err = lookupPositiveSeconds(lookup, "AGENT_RUN_TIMEOUT_SECONDS", defaultAgentRunTimeoutSeconds)
	if err != nil {
		return Config{}, err
	}

	cfg.AgentMaxConcurrency, err = lookupInt(lookup, "AGENT_MAX_CONCURRENCY", defaultAgentMaxConcurrency)
	if err != nil {
		return Config{}, err
	}
	if cfg.AgentMaxConcurrency < 1 {
		return Config{}, fmt.Errorf("AGENT_MAX_CONCURRENCY must be >= 1, got %d", cfg.AgentMaxConcurrency)
	}

	cfg.AgentShutdownTimeout, err = lookupPositiveSeconds(lookup, "AGENT_SHUTDOWN_TIMEOUT_SECONDS", defaultAgentShutdownTimeoutSeconds)
	if err != nil {
		return Config{}, err
	}

	rawMode := strings.ToLower(lookupString(lookup, "AGENT_EXECUTION_MODE", string(defaultAgentExecutionMode)))
	switch ExecutionMode(rawMode) {
	case ExecutionModeAsync, ExecutionModeSync:
		cfg.AgentExecutionMode = ExecutionMode(rawMode)
	default:
		return Config{}, fmt.Errorf("AGENT_EXECUTION_MODE must be %q or %q, got %q", ExecutionModeAsync, ExecutionModeSync, rawMode)
	}

	defaultHoldStream := lookupString(lookup, "VERCEL", "") == "1" && cfg.AgentExecutionMode == ExecutionModeAsync
	cfg.AgentHoldStream, err = lookupBool(lookup, "AGENT_HOLD_STREAM", defaultHoldStream)
	if err != nil {
		return Config{}, err
	}
	cfg.AgentHoldKeepalive, err = lookupPositiveSeconds(lookup, "AGENT_HOLD_KEEPALIVE_SECONDS", defaultAgentHoldKeepaliveSeconds)
	if err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// Addr returns the host:port bind address for net/http.Server.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// EffectiveGeminiModel2 returns the model ID used for the secondary Gemini key.
// It prefers GEMINI_MODEL_2, falls back to GEMINI_MODEL, and finally gemini-3.5-flash-lite.
func (c Config) EffectiveGeminiModel2() string {
	if !isPlaceholderOrEmpty(c.GeminiModel2) {
		return strings.TrimSpace(c.GeminiModel2)
	}
	if !isPlaceholderOrEmpty(c.GeminiModel) {
		return strings.TrimSpace(c.GeminiModel)
	}
	return defaultGeminiModel2
}

// HasGemini1 reports whether primary Gemini API key #1 and model ID are configured.
func (c Config) HasGemini1() bool {
	return !isPlaceholderOrEmpty(c.GeminiAPIKey) && !isPlaceholderOrEmpty(c.GeminiModel)
}

// HasGemini2 reports whether secondary Gemini API key #2 is configured.
func (c Config) HasGemini2() bool {
	return !isPlaceholderOrEmpty(c.GeminiAPIKey2)
}

// HasGroq reports whether Groq API key and model ID are configured.
func (c Config) HasGroq() bool {
	return !isPlaceholderOrEmpty(c.GroqAPIKey) && !isPlaceholderOrEmpty(c.GroqModel)
}

// HasNvidia reports whether emergency NVIDIA NIM API key and model ID are configured.
func (c Config) HasNvidia() bool {
	return !isPlaceholderOrEmpty(c.NvidiaAPIKey) && !isPlaceholderOrEmpty(c.NvidiaModel)
}

// HasAnyProvider reports whether at least one LLM provider is configured.
func (c Config) HasAnyProvider() bool {
	return c.HasGemini1() || c.HasGroq() || c.HasGemini2() || c.HasNvidia()
}

// HasExtraProviders reports whether any fallback/rotation provider beyond Gemini key #1 is configured.
func (c Config) HasExtraProviders() bool {
	return c.HasGroq() || c.HasGemini2() || c.HasNvidia()
}

// ConfiguredSecrets returns all non-empty secret values for redaction.
func (c Config) ConfiguredSecrets() []string {
	return []string{
		c.AgentToCoreSecret,
		c.CoreToAgentSecret,
		c.GeminiAPIKey,
		c.GeminiAPIKey2,
		c.GroqAPIKey,
		c.NvidiaAPIKey,
	}
}

// Missing returns the deterministic list of required readiness environment
// variables that are empty or still set to documentation placeholders.
// When at least one provider (Gemini 1, Groq, Gemini 2, or NVIDIA NIM) is ready,
// missing LLM vars are omitted so fallback-only deployments can run.
func (c Config) Missing() []string {
	var missing []string
	if !c.HasAnyProvider() {
		if isPlaceholderOrEmpty(c.GeminiAPIKey) {
			missing = append(missing, "GEMINI_API_KEY")
		}
		if isPlaceholderOrEmpty(c.GeminiModel) {
			missing = append(missing, "GEMINI_MODEL")
		}
	}
	if isPlaceholderOrEmpty(c.AgentToCoreSecret) {
		missing = append(missing, "AGENT_TO_CORE_SHARED_SECRET")
	}
	if isPlaceholderOrEmpty(c.CoreToAgentSecret) {
		missing = append(missing, "CORE_TO_AGENT_SHARED_SECRET")
	}
	if strings.TrimSpace(c.CoreBackendBaseURL) == "" {
		missing = append(missing, "CORE_BACKEND_BASE_URL")
	}
	return missing
}

// IsReady reports whether at least one LLM provider, both shared secrets, and
// Core API URL are configured with non-placeholder values.
func (c Config) IsReady() (bool, []string) {
	missing := c.Missing()
	return len(missing) == 0, missing
}

// String implements fmt.Stringer with secret values redacted.
func (c Config) String() string {
	return fmt.Sprintf(
		"Config{AppEnv:%s Host:%s Port:%d GeminiAPIKey:%s GeminiModel:%s GeminiAPIKey2:%s GeminiModel2:%s GeminiTemperature:%g GeminiBaseURL:%s GroqAPIKey:%s GroqModel:%s GroqBaseURL:%s NvidiaAPIKey:%s NvidiaModel:%s NvidiaBaseURL:%s LLMProviderTimeout:%s LLMCooldown:%s ADKAppName:%s AgentUserID:%s CoreBackendBaseURL:%s AgentToCoreSecret:%s CoreToAgentSecret:%s CoreAPITimeout:%s CoreAPIConnectTimeout:%s CoreAPIResponseHeaderTimeout:%s AgentMaxIterations:%d AgentMaxToolCalls:%d AgentRunTimeout:%s AgentMaxConcurrency:%d AgentShutdownTimeout:%s AgentExecutionMode:%s}",
		c.AppEnv,
		c.Host,
		c.Port,
		secretStatus(c.GeminiAPIKey),
		modelStatus(c.GeminiModel),
		secretStatus(c.GeminiAPIKey2),
		modelStatus(c.GeminiModel2),
		c.GeminiTemperature,
		c.GeminiBaseURL,
		secretStatus(c.GroqAPIKey),
		modelStatus(c.GroqModel),
		c.GroqBaseURL,
		secretStatus(c.NvidiaAPIKey),
		modelStatus(c.NvidiaModel),
		c.NvidiaBaseURL,
		c.LLMProviderTimeout,
		c.LLMCooldown,
		c.ADKAppName,
		c.AgentUserID,
		c.CoreBackendBaseURL,
		secretStatus(c.AgentToCoreSecret),
		secretStatus(c.CoreToAgentSecret),
		c.CoreAPITimeout,
		c.CoreAPIConnectTimeout,
		c.CoreAPIResponseHeaderTimeout,
		c.AgentMaxIterations,
		c.AgentMaxToolCalls,
		c.AgentRunTimeout,
		c.AgentMaxConcurrency,
		c.AgentShutdownTimeout,
		c.AgentExecutionMode,
	)
}

// LogValue implements slog.LogValuer with secret values masked.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("appEnv", c.AppEnv),
		slog.String("host", c.Host),
		slog.Int("port", c.Port),
		slog.String("geminiApiKey", secretStatus(c.GeminiAPIKey)),
		slog.String("geminiModel", modelStatus(c.GeminiModel)),
		slog.String("geminiApiKey2", secretStatus(c.GeminiAPIKey2)),
		slog.String("geminiModel2", modelStatus(c.GeminiModel2)),
		slog.Float64("geminiTemperature", c.GeminiTemperature),
		slog.String("geminiBaseUrl", c.GeminiBaseURL),
		slog.String("groqApiKey", secretStatus(c.GroqAPIKey)),
		slog.String("groqModel", modelStatus(c.GroqModel)),
		slog.String("groqBaseUrl", c.GroqBaseURL),
		slog.String("nvidiaApiKey", secretStatus(c.NvidiaAPIKey)),
		slog.String("nvidiaModel", modelStatus(c.NvidiaModel)),
		slog.String("nvidiaBaseUrl", c.NvidiaBaseURL),
		slog.Duration("llmProviderTimeout", c.LLMProviderTimeout),
		slog.Duration("llmCooldown", c.LLMCooldown),
		slog.String("adkAppName", c.ADKAppName),
		slog.String("agentUserId", c.AgentUserID),
		slog.String("coreBackendBaseUrl", c.CoreBackendBaseURL),
		slog.String("agentToCoreSecret", secretStatus(c.AgentToCoreSecret)),
		slog.String("coreToAgentSecret", secretStatus(c.CoreToAgentSecret)),
		slog.Duration("coreApiTimeout", c.CoreAPITimeout),
		slog.Duration("coreApiConnectTimeout", c.CoreAPIConnectTimeout),
		slog.Duration("coreApiResponseHeaderTimeout", c.CoreAPIResponseHeaderTimeout),
		slog.Int("agentMaxIterations", c.AgentMaxIterations),
		slog.Int("agentMaxToolCalls", c.AgentMaxToolCalls),
		slog.Duration("agentRunTimeout", c.AgentRunTimeout),
		slog.Int("agentMaxConcurrency", c.AgentMaxConcurrency),
		slog.Duration("agentShutdownTimeout", c.AgentShutdownTimeout),
		slog.String("agentExecutionMode", string(c.AgentExecutionMode)),
	)
}

func lookupString(lookup func(string) (string, bool), key, fallback string) string {
	val, ok := lookup(key)
	if !ok {
		return fallback
	}
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return fallback
	}
	return trimmed
}

func lookupBool(lookup func(string) (string, bool), key string, fallback bool) (bool, error) {
	raw, ok := lookup(key)
	if !ok {
		return fallback, nil
	}
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return fallback, nil
	}
	switch trimmed {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be true or false, got %q", key, strings.TrimSpace(raw))
	}
}

func lookupInt(lookup func(string) (string, bool), key string, fallback int) (int, error) {
	raw, ok := lookup(key)
	if !ok {
		return fallback, nil
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, fmt.Errorf("%s must be a valid integer, got %q", key, trimmed)
	}
	return parsed, nil
}

func lookupFloat64(lookup func(string) (string, bool), key string, fallback float64) (float64, error) {
	raw, ok := lookup(key)
	if !ok {
		return fallback, nil
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseFloat(trimmed, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be a valid float, got %q", key, trimmed)
	}
	return parsed, nil
}

func lookupPositiveSeconds(lookup func(string) (string, bool), key string, fallback int) (time.Duration, error) {
	n, err := lookupInt(lookup, key, fallback)
	if err != nil {
		return 0, err
	}
	if n <= 0 {
		return 0, fmt.Errorf("%s must be > 0, got %d", key, n)
	}
	if int64(n) > maxDurationSeconds {
		return 0, fmt.Errorf("%s is too large: %d", key, n)
	}
	return time.Duration(n) * time.Second, nil
}

func validateHTTPBaseURL(key, raw string) (string, error) {
	if strings.ContainsAny(raw, " \t\r\n") {
		return "", fmt.Errorf("%s must not contain whitespace", key)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%s must be a valid URL: %w", key, err)
	}
	if u.Opaque != "" {
		return "", fmt.Errorf("%s must be a valid http or https URL", key)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%s scheme must be http or https, got %q", key, u.Scheme)
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("%s must include a non-empty host", key)
	}
	if u.User != nil {
		return "", fmt.Errorf("%s must not contain embedded credentials", key)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%s must not contain query parameters or fragments", key)
	}
	return strings.TrimRight(raw, "/"), nil
}

func isPlaceholderOrEmpty(s string) bool {
	trimmed := strings.TrimSpace(s)
	return trimmed == "" ||
		strings.EqualFold(trimmed, "replace_me") ||
		strings.EqualFold(trimmed, "configure_model_id")
}

func secretStatus(s string) string {
	if isPlaceholderOrEmpty(s) {
		return "[UNSET]"
	}
	return "[SET]"
}

func modelStatus(s string) string {
	if isPlaceholderOrEmpty(s) {
		return "[UNSET]"
	}
	return strings.TrimSpace(s)
}
