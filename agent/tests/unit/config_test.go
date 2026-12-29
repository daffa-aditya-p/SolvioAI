package unit_test

import (
	"bytes"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"solvio-agent/internal/config"
)

func mapLookup(values map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := values[k]
		return v, ok
	}
}

func TestConfigLoadDefaults(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFrom(mapLookup(map[string]string{}))
	require.NoError(t, err)

	assert.Equal(t, "development", cfg.AppEnv)
	assert.Equal(t, "0.0.0.0", cfg.Host)
	assert.Equal(t, 8000, cfg.Port)
	assert.Equal(t, "0.0.0.0:8000", cfg.Addr())
	assert.Equal(t, "", cfg.GeminiAPIKey)
	assert.Equal(t, "", cfg.GeminiModel)
	assert.InDelta(t, 0.2, cfg.GeminiTemperature, 1e-9)
	assert.Equal(t, "", cfg.GeminiBaseURL)
	assert.Equal(t, "solvio-agent", cfg.ADKAppName)
	assert.Equal(t, "solvio-agent-service", cfg.AgentUserID)
	assert.Equal(t, "http://localhost:3000", cfg.CoreBackendBaseURL)
	assert.Equal(t, "", cfg.AgentToCoreSecret)
	assert.Equal(t, "", cfg.CoreToAgentSecret)
	assert.Equal(t, 10*time.Second, cfg.CoreAPITimeout)
	assert.Equal(t, 3*time.Second, cfg.CoreAPIConnectTimeout)
	assert.Equal(t, 7*time.Second, cfg.CoreAPIResponseHeaderTimeout)
	assert.Equal(t, 12, cfg.AgentMaxIterations)
	assert.Equal(t, 24, cfg.AgentMaxToolCalls)
	assert.Equal(t, 180*time.Second, cfg.AgentRunTimeout)
	assert.Equal(t, 2, cfg.AgentMaxConcurrency)
	assert.Equal(t, 10*time.Second, cfg.AgentShutdownTimeout)
	assert.Equal(t, config.ExecutionModeAsync, cfg.AgentExecutionMode)

	ready, missing := cfg.IsReady()
	assert.False(t, ready)
	assert.Equal(t, []string{
		"GEMINI_API_KEY",
		"GEMINI_MODEL",
		"AGENT_TO_CORE_SHARED_SECRET",
		"CORE_TO_AGENT_SHARED_SECRET",
	}, missing)
}

func TestConfigLoadValidFullEnv(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFrom(mapLookup(map[string]string{
		"APP_ENV":                                  "production",
		"HOST":                                     "127.0.0.1",
		"PORT":                                     "9090",
		"GEMINI_API_KEY":                           "real-gemini-key-value",
		"GEMINI_MODEL":                             "gemini-2.5-flash",
		"GEMINI_TEMPERATURE":                       "0",
		"GEMINI_BASE_URL":                          "https://proxy.example.com/v1///",
		"ADK_APP_NAME":                             "custom-app",
		"AGENT_USER_ID":                            "custom-user",
		"CORE_BACKEND_BASE_URL":                    "https://core.example.com/",
		"AGENT_TO_CORE_SHARED_SECRET":              "agent-to-core-super-secret",
		"CORE_TO_AGENT_SHARED_SECRET":              "core-to-agent-super-secret",
		"CORE_API_TIMEOUT_SECONDS":                 "15",
		"CORE_API_CONNECT_TIMEOUT_SECONDS":         "5",
		"CORE_API_RESPONSE_HEADER_TIMEOUT_SECONDS": "10",
		"AGENT_MAX_ITERATIONS":                     "16",
		"AGENT_MAX_TOOL_CALLS":                     "32",
		"AGENT_RUN_TIMEOUT_SECONDS":                "200",
		"AGENT_MAX_CONCURRENCY":                    "4",
		"AGENT_SHUTDOWN_TIMEOUT_SECONDS":           "20",
		"AGENT_EXECUTION_MODE":                     " SYNC ",
	}))
	require.NoError(t, err)

	assert.Equal(t, "127.0.0.1:9090", cfg.Addr())
	assert.Equal(t, "https://core.example.com", cfg.CoreBackendBaseURL)
	assert.Equal(t, "https://proxy.example.com/v1", cfg.GeminiBaseURL)
	assert.Equal(t, config.ExecutionModeSync, cfg.AgentExecutionMode)
	assert.Equal(t, 16, cfg.AgentMaxIterations)
	assert.Equal(t, 32, cfg.AgentMaxToolCalls)

	ready, missing := cfg.IsReady()
	assert.True(t, ready)
	assert.Empty(t, missing)
}

func TestConfigReadinessPlaceholders(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFrom(mapLookup(map[string]string{
		"GEMINI_API_KEY":              "REPLACE_ME",
		"GEMINI_MODEL":                "configure_model_id",
		"AGENT_TO_CORE_SHARED_SECRET": "replace_me",
		"CORE_TO_AGENT_SHARED_SECRET": "valid-secret-value",
	}))
	require.NoError(t, err)

	ready, missing := cfg.IsReady()
	assert.False(t, ready)
	assert.Equal(t, []string{
		"GEMINI_API_KEY",
		"GEMINI_MODEL",
		"AGENT_TO_CORE_SHARED_SECRET",
	}, missing)
}

func TestConfigValidationRejections(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		env  map[string]string
	}{
		{"port zero", map[string]string{"PORT": "0"}},
		{"port too high", map[string]string{"PORT": "65536"}},
		{"port non-int", map[string]string{"PORT": "abc"}},
		{"temp negative", map[string]string{"GEMINI_TEMPERATURE": "-0.1"}},
		{"temp above 2", map[string]string{"GEMINI_TEMPERATURE": "2.01"}},
		{"temp NaN", map[string]string{"GEMINI_TEMPERATURE": "NaN"}},
		{"temp Inf", map[string]string{"GEMINI_TEMPERATURE": "Inf"}},
		{"temp -Inf", map[string]string{"GEMINI_TEMPERATURE": "-Inf"}},
		{"temp invalid", map[string]string{"GEMINI_TEMPERATURE": "warm"}},
		{"core URL ftp scheme", map[string]string{"CORE_BACKEND_BASE_URL": "ftp://core.local"}},
		{"core URL javascript scheme", map[string]string{"CORE_BACKEND_BASE_URL": "javascript:alert(1)"}},
		{"core URL missing host", map[string]string{"CORE_BACKEND_BASE_URL": "http://"}},
		{"core URL whitespace", map[string]string{"CORE_BACKEND_BASE_URL": "http://local host:3000"}},
		{"core URL credentials", map[string]string{"CORE_BACKEND_BASE_URL": "http://user:pass@localhost:3000"}},
		{"core URL query", map[string]string{"CORE_BACKEND_BASE_URL": "http://localhost:3000?foo=bar"}},
		{"gemini base URL invalid scheme", map[string]string{"GEMINI_BASE_URL": "ws://proxy.local"}},
		{"gemini base URL missing host", map[string]string{"GEMINI_BASE_URL": "https:///v1"}},
		{"timeout zero", map[string]string{"CORE_API_TIMEOUT_SECONDS": "0"}},
		{"timeout negative", map[string]string{"CORE_API_TIMEOUT_SECONDS": "-1"}},
		{"timeout suffix", map[string]string{"CORE_API_TIMEOUT_SECONDS": "10s"}},
		{"timeout overflow", map[string]string{"CORE_API_TIMEOUT_SECONDS": "9999999999999"}},
		{"connect exceeds total", map[string]string{"CORE_API_TIMEOUT_SECONDS": "5", "CORE_API_CONNECT_TIMEOUT_SECONDS": "6"}},
		{"header exceeds total", map[string]string{"CORE_API_TIMEOUT_SECONDS": "5", "CORE_API_RESPONSE_HEADER_TIMEOUT_SECONDS": "6"}},
		{"run timeout zero", map[string]string{"AGENT_RUN_TIMEOUT_SECONDS": "0"}},
		{"shutdown timeout zero", map[string]string{"AGENT_SHUTDOWN_TIMEOUT_SECONDS": "0"}},
		{"max iterations zero", map[string]string{"AGENT_MAX_ITERATIONS": "0"}},
		{"max tool calls zero", map[string]string{"AGENT_MAX_TOOL_CALLS": "0"}},
		{"max tool calls below max iterations", map[string]string{"AGENT_MAX_ITERATIONS": "10", "AGENT_MAX_TOOL_CALLS": "9"}},
		{"max concurrency zero", map[string]string{"AGENT_MAX_CONCURRENCY": "0"}},
		{"execution mode invalid", map[string]string{"AGENT_EXECUTION_MODE": "batch"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := config.LoadFrom(mapLookup(tc.env))
			require.Error(t, err)
		})
	}

	t.Run("nil lookup", func(t *testing.T) {
		t.Parallel()
		_, err := config.LoadFrom(nil)
		require.Error(t, err)
	})
}

func TestConfigStringAndLogValueHideSecrets(t *testing.T) {
	t.Parallel()

	const (
		geminiSecret = "AIzaSuperSecretGeminiKey987654321"
		agentSecret  = "agent-secret-never-log-this-111"
		coreSecret   = "core-secret-never-log-this-222"
	)

	cfg, err := config.LoadFrom(mapLookup(map[string]string{
		"GEMINI_API_KEY":              geminiSecret,
		"GEMINI_MODEL":                "gemini-2.5-flash",
		"AGENT_TO_CORE_SHARED_SECRET": agentSecret,
		"CORE_TO_AGENT_SHARED_SECRET": coreSecret,
	}))
	require.NoError(t, err)

	str := cfg.String()
	assert.NotContains(t, str, geminiSecret)
	assert.NotContains(t, str, agentSecret)
	assert.NotContains(t, str, coreSecret)
	assert.Contains(t, str, "[SET]")
	assert.Contains(t, str, "gemini-2.5-flash")

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	logger.Info("config loaded", "cfg", cfg)
	logged := buf.String()
	assert.NotContains(t, logged, geminiSecret)
	assert.NotContains(t, logged, agentSecret)
	assert.NotContains(t, logged, coreSecret)
	assert.Contains(t, logged, "[SET]")
}

func TestConfigAddrIPv6(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFrom(mapLookup(map[string]string{
		"HOST": "::1",
		"PORT": "8080",
	}))
	require.NoError(t, err)
	assert.Equal(t, "[::1]:8080", cfg.Addr())
}
