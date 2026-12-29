package unit

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	adkmodel "google.golang.org/adk/model"
	"google.golang.org/genai"

	"solvio-agent/internal/agent"
	"solvio-agent/internal/config"
	"solvio-agent/internal/coreapi"
)

type stubLLM struct {
	name string
	fn   func(ctx context.Context, req *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error)
	mu   sync.Mutex
	reqs []*adkmodel.LLMRequest
}

func (s *stubLLM) Name() string { return s.name }

func (s *stubLLM) GenerateContent(ctx context.Context, req *adkmodel.LLMRequest, _ bool) iter.Seq2[*adkmodel.LLMResponse, error] {
	return func(yield func(*adkmodel.LLMResponse, error) bool) {
		s.mu.Lock()
		s.reqs = append(s.reqs, req)
		s.mu.Unlock()
		resp, err := s.fn(ctx, req)
		if err != nil {
			yield(nil, err)
			return
		}
		yield(resp, nil)
	}
}

func (s *stubLLM) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.reqs)
}

func okTextResp(text string) *adkmodel.LLMResponse {
	return &adkmodel.LLMResponse{
		Content:      &genai.Content{Role: genai.RoleModel, Parts: []*genai.Part{genai.NewPartFromText(text)}},
		TurnComplete: true,
	}
}

func firstRespText(t *testing.T, llm adkmodel.LLM, ctx context.Context, req *adkmodel.LLMRequest) (string, error) {
	t.Helper()
	for resp, err := range llm.GenerateContent(ctx, req, false) {
		if err != nil {
			return "", err
		}
		if resp != nil && resp.Content != nil && len(resp.Content.Parts) > 0 {
			return resp.Content.Parts[0].Text, nil
		}
	}
	return "", errors.New("no response yielded")
}

func TestMultiLLM_RoundRobinPrimaryAndEmergencyUnused(t *testing.T) {
	g1 := &stubLLM{name: "gemini-1", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) { return okTextResp("from-g1"), nil }}
	gq := &stubLLM{name: "groq", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) { return okTextResp("from-groq"), nil }}
	g2 := &stubLLM{name: "gemini-2", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) { return okTextResp("from-g2"), nil }}
	nv := &stubLLM{name: "nvidia-nim", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) { return okTextResp("from-nv"), nil }}

	m, err := agent.NewMultiLLM(agent.MultiLLMConfig{
		Primaries: []agent.ProviderEntry{
			{Name: "gemini-1", Model: "gemini-3.5-flash-lite", Role: agent.ProviderRolePrimary, LLM: g1, IsGemini: true},
			{Name: "groq", Model: "qwen/qwen3.8-27b", Role: agent.ProviderRolePrimary, LLM: gq},
			{Name: "gemini-2", Model: "gemini-3.5-flash-lite", Role: agent.ProviderRolePrimary, LLM: g2, IsGemini: true},
		},
		Emergency: []agent.ProviderEntry{
			{Name: "nvidia-nim", Model: "nvidia/nemotron-3.5-lightning-30b-a3b", Role: agent.ProviderRoleEmergency, LLM: nv},
		},
	})
	if err != nil {
		t.Fatalf("NewMultiLLM error: %v", err)
	}

	req := &adkmodel.LLMRequest{Config: &genai.GenerateContentConfig{}}
	want := []string{"from-g1", "from-groq", "from-g2", "from-g1"}
	for i, exp := range want {
		got, err := firstRespText(t, m, agent.WithRunLLMState(context.Background()), req)
		if err != nil {
			t.Fatalf("run %d unexpected error: %v", i, err)
		}
		if got != exp {
			t.Fatalf("run %d got %q want %q", i, got, exp)
		}
	}
	if nv.calls() != 0 {
		t.Fatalf("emergency nvidia-nim must NOT be called when primaries succeed, got %d", nv.calls())
	}

	// Verify gemini-3* ThinkingConfig injection happened cleanly without mutating caller req.
	g1.mu.Lock()
	defer g1.mu.Unlock()
	if g1.reqs[0].Config.ThinkingConfig == nil || g1.reqs[0].Config.ThinkingConfig.ThinkingLevel != genai.ThinkingLevelMedium {
		t.Fatalf("expected ThinkingLevelMedium on gemini-3.5-flash-lite, got %+v", g1.reqs[0].Config.ThinkingConfig)
	}
	if req.Config.ThinkingConfig != nil {
		t.Fatalf("caller request Config must not be mutated")
	}
}

func TestMultiLLM_StickyWithinRunAndFailoverToNextPrimary(t *testing.T) {
	var g1Calls atomic.Int32
	g1 := &stubLLM{name: "gemini-1", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) {
		if g1Calls.Add(1) == 2 {
			return nil, &genai.APIError{Code: 429, Status: "RESOURCE_EXHAUSTED", Message: "quota exceeded"}
		}
		return okTextResp("g1-turn"), nil
	}}
	gq := &stubLLM{name: "groq", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) {
		return okTextResp("groq-turn"), nil
	}}
	g2 := &stubLLM{name: "gemini-2", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) {
		return okTextResp("g2-turn"), nil
	}}

	m, err := agent.NewMultiLLM(agent.MultiLLMConfig{
		Primaries: []agent.ProviderEntry{
			{Name: "gemini-1", Model: "gemini-3.5-flash-lite", LLM: g1, IsGemini: true},
			{Name: "groq", Model: "qwen/qwen3.8-27b", LLM: gq},
			{Name: "gemini-2", Model: "gemini-3.5-flash-lite", LLM: g2, IsGemini: true},
		},
		DefaultCooldown: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewMultiLLM error: %v", err)
	}

	ctx := agent.WithRunLLMState(context.Background())
	req := &adkmodel.LLMRequest{}

	if got, err := firstRespText(t, m, ctx, req); err != nil || got != "g1-turn" {
		t.Fatalf("turn 1 got (%q, %v), want g1-turn", got, err)
	}
	// Turn 2: gemini-1 returns 429 -> seamless failover to groq.
	if got, err := firstRespText(t, m, ctx, req); err != nil || got != "groq-turn" {
		t.Fatalf("turn 2 got (%q, %v), want groq-turn", got, err)
	}
	// Turn 3: sticky on groq (does not bounce back to cooled gemini-1).
	if got, err := firstRespText(t, m, ctx, req); err != nil || got != "groq-turn" {
		t.Fatalf("turn 3 got (%q, %v), want groq-turn", got, err)
	}
	if g2.calls() != 0 {
		t.Fatalf("gemini-2 should not have been called, got %d", g2.calls())
	}
}

func TestMultiLLM_EmergencyOnlyWhenAllPrimariesFailAndCooldownSkips(t *testing.T) {
	now := time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	var g1Fail atomic.Bool
	g1Fail.Store(true)
	g1 := &stubLLM{name: "gemini-1", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) {
		if g1Fail.Load() {
			return nil, &genai.APIError{Code: 503, Status: "UNAVAILABLE", Message: "high demand right now"}
		}
		return okTextResp("g1-recovered"), nil
	}}
	gq := &stubLLM{name: "groq", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) {
		return nil, errors.New("HTTP 401 ACCESS_TOKEN_TYPE_UNSUPPORTED")
	}}
	g2 := &stubLLM{name: "gemini-2", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) {
		return nil, context.DeadlineExceeded
	}}
	nv := &stubLLM{name: "nvidia-nim", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) {
		return okTextResp("nvidia-emergency"), nil
	}}

	m, err := agent.NewMultiLLM(agent.MultiLLMConfig{
		Primaries: []agent.ProviderEntry{
			{Name: "gemini-1", Model: "gemini-3.5-flash-lite", LLM: g1, IsGemini: true},
			{Name: "groq", Model: "qwen/qwen3.8-27b", LLM: gq},
			{Name: "gemini-2", Model: "gemini-3.5-flash-lite", LLM: g2, IsGemini: true},
		},
		Emergency: []agent.ProviderEntry{
			{Name: "nvidia-nim", Model: "nvidia/nemotron-3.5-lightning-30b-a3b", LLM: nv},
		},
		DefaultCooldown: 30 * time.Second,
		Now:             clock,
	})
	if err != nil {
		t.Fatalf("NewMultiLLM error: %v", err)
	}

	req := &adkmodel.LLMRequest{}
	got, err := firstRespText(t, m, agent.WithRunLLMState(context.Background()), req)
	if err != nil || got != "nvidia-emergency" {
		t.Fatalf("expected nvidia-emergency, got (%q, %v)", got, err)
	}
	if g1.calls() != 1 || gq.calls() != 1 || g2.calls() != 1 || nv.calls() != 1 {
		t.Fatalf("unexpected call counts g1=%d gq=%d g2=%d nv=%d", g1.calls(), gq.calls(), g2.calls(), nv.calls())
	}

	// Second call while all primaries are in cooldown jumps straight to NVIDIA NIM.
	got, err = firstRespText(t, m, agent.WithRunLLMState(context.Background()), req)
	if err != nil || got != "nvidia-emergency" {
		t.Fatalf("expected cooldown jump to nvidia-emergency, got (%q, %v)", got, err)
	}
	if g1.calls() != 1 || gq.calls() != 1 || g2.calls() != 1 || nv.calls() != 2 {
		t.Fatalf("cooldown should skip primaries: g1=%d gq=%d g2=%d nv=%d", g1.calls(), gq.calls(), g2.calls(), nv.calls())
	}

	// Verify snapshot shows cooldown states and error kinds without secrets.
	snap := m.Snapshot()
	byName := make(map[string]agent.ProviderStatusSnapshot, len(snap))
	for _, s := range snap {
		byName[s.Name] = s
	}
	if byName["gemini-1"].LastErrorKind != string(agent.ErrKindHighDemand) || byName["gemini-1"].State != "cooldown" {
		t.Fatalf("unexpected gemini-1 snapshot: %+v", byName["gemini-1"])
	}
	if byName["groq"].LastErrorKind != string(agent.ErrKindAuth) {
		t.Fatalf("unexpected groq snapshot: %+v", byName["groq"])
	}
	if byName["gemini-2"].LastErrorKind != string(agent.ErrKindTimeout) {
		t.Fatalf("unexpected gemini-2 snapshot: %+v", byName["gemini-2"])
	}
	if byName["nvidia-nim"].State != "healthy" || byName["nvidia-nim"].SuccessesTotal != 2 {
		t.Fatalf("unexpected nvidia-nim snapshot: %+v", byName["nvidia-nim"])
	}

	// Advance past gemini-1 cooldown (30s) and let it recover.
	g1Fail.Store(false)
	advance(31 * time.Second)
	got, err = firstRespText(t, m, agent.WithRunLLMState(context.Background()), req)
	if err != nil || got != "g1-recovered" {
		t.Fatalf("expected g1-recovered after cooldown, got (%q, %v)", got, err)
	}
}

func TestMultiLLM_ParentCancelStopsFailover(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	g1 := &stubLLM{name: "gemini-1", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) {
		cancel()
		return nil, context.Canceled
	}}
	gq := &stubLLM{name: "groq", fn: func(_ context.Context, _ *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) {
		return okTextResp("should-not-run"), nil
	}}

	m, err := agent.NewMultiLLM(agent.MultiLLMConfig{
		Primaries: []agent.ProviderEntry{
			{Name: "gemini-1", Model: "gemini-3.5-flash-lite", LLM: g1},
			{Name: "groq", Model: "qwen/qwen3.8-27b", LLM: gq},
		},
	})
	if err != nil {
		t.Fatalf("NewMultiLLM error: %v", err)
	}
	if _, err := firstRespText(t, m, ctx, &adkmodel.LLMRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if gq.calls() != 0 {
		t.Fatalf("groq must not run after parent cancel, got %d", gq.calls())
	}
}

func TestOpenAICompatLLM_ToolCallsAndThinkStripping(t *testing.T) {
	var captured map[string]any
	var authHeader string
	step := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Errorf("decode request failed: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		step++
		if step == 1 {
			_, _ = w.Write([]byte(`{
				"model": "qwen/qwen3.8-27b",
				"choices": [{
					"finish_reason": "tool_calls",
					"message": {
						"role": "assistant",
						"content": "<think>checking case first</think>",
						"tool_calls": [{
							"id": "call_abc",
							"type": "function",
							"function": {
								"name": "get_case_details",
								"arguments": "{\"caseId\":\"CASE-1\"}"
							}
						}]
					}
				}],
				"usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}
			}`))
			return
		}
		_, _ = w.Write([]byte(`{
			"model": "qwen/qwen3.8-27b",
			"choices": [{
				"finish_reason": "stop",
				"message": {
					"role": "assistant",
					"content": "<think>internal reasoning</think>Proposal submitted cleanly."
				}
			}]
		}`))
	}))
	defer srv.Close()

	llm, err := agent.NewOpenAICompatLLM(agent.OpenAICompatConfig{
		Name:                   "groq",
		Model:                  "qwen/qwen3.8-27b",
		APIKey:                 "gsk_test_fake_key_1234567890",
		Endpoint:               srv.URL,
		Temperature:            0.2,
		MaxTokens:              2048,
		UseMaxCompletionTokens: true,
		ExtraBody:              map[string]any{"reasoning_effort": "default"},
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatLLM error: %v", err)
	}

	req1 := &adkmodel.LLMRequest{
		Contents: []*genai.Content{genai.NewContentFromText("Investigate CASE-1", genai.RoleUser)},
		Config: &genai.GenerateContentConfig{
			SystemInstruction: genai.NewContentFromText("You are KITO", genai.RoleUser),
			Tools: []*genai.Tool{{
				FunctionDeclarations: []*genai.FunctionDeclaration{{
					Name:        "get_case_details",
					Description: "Fetch case details",
					ParametersJsonSchema: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"caseId": map[string]any{"type": "string"},
						},
						"required": []string{"caseId"},
					},
				}},
			}},
		},
	}

	var resp1 *adkmodel.LLMResponse
	for r, err := range llm.GenerateContent(context.Background(), req1, false) {
		if err != nil {
			t.Fatalf("step 1 error: %v", err)
		}
		resp1 = r
	}
	if authHeader != "Bearer gsk_test_fake_key_1234567890" {
		t.Fatalf("unexpected auth header: %q", authHeader)
	}
	if captured["max_completion_tokens"] != float64(2048) || captured["reasoning_effort"] != "default" {
		t.Fatalf("unexpected groq payload fields: %+v", captured)
	}
	if resp1 == nil || len(resp1.Content.Parts) != 1 || resp1.Content.Parts[0].FunctionCall == nil {
		t.Fatalf("expected single stripped FunctionCall part, got %+v", resp1)
	}
	fc := resp1.Content.Parts[0].FunctionCall
	if fc.Name != "get_case_details" || fc.ID != "call_abc" || fc.Args["caseId"] != "CASE-1" {
		t.Fatalf("unexpected FunctionCall: %+v", fc)
	}

	// Step 2: send FunctionResponse WITHOUT ID — adapter must match call_abc by name queue.
	req2 := &adkmodel.LLMRequest{
		Contents: []*genai.Content{
			genai.NewContentFromText("Investigate CASE-1", genai.RoleUser),
			resp1.Content,
			{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromFunctionResponse("get_case_details", map[string]any{"status": "OPEN"})}},
		},
	}
	gotText, err := firstRespText(t, llm, context.Background(), req2)
	if err != nil {
		t.Fatalf("step 2 error: %v", err)
	}
	if gotText != "Proposal submitted cleanly." {
		t.Fatalf("expected stripped text, got %q", gotText)
	}
	msgs := captured["messages"].([]any)
	toolMsg := msgs[len(msgs)-1].(map[string]any)
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call_abc" {
		t.Fatalf("expected matched tool message, got %+v", toolMsg)
	}
}

func TestOpenAICompatLLM_ErrorClassificationAndRedaction(t *testing.T) {
	fakeKey := "nvapi-fake_secret_token_9876543210"
	cases := []struct {
		name     string
		status   int
		hdr      map[string]string
		body     string
		wantKind agent.ProviderErrorKind
		wantRA   time.Duration
	}{
		{"429_retry_after", 429, map[string]string{"Retry-After": "45"}, `{"error":{"message":"rate limit hit"}}`, agent.ErrKindRateLimit, 45 * time.Second},
		{"503_high_demand", 503, nil, `{"error":{"message":"model overloaded high demand"}}`, agent.ErrKindHighDemand, 0},
		{"401_leaked_key", 401, nil, `invalid key ` + fakeKey, agent.ErrKindAuth, 0},
		{"malformed_json", 200, nil, `{not json`, agent.ErrKindInvalidResponse, 0},
		{"truncated_tool_args", 200, nil, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"1","type":"function","function":{"name":"foo","arguments":"{\"x\":"}}]}}]}`, agent.ErrKindInvalidResponse, 0},
		{"empty_choices", 200, nil, `{"choices":[]}`, agent.ErrKindEmptyResponse, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range tc.hdr {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			llm, err := agent.NewOpenAICompatLLM(agent.OpenAICompatConfig{
				Name:     "nvidia-nim",
				Model:    "nvidia/nemotron-3.5-lightning-30b-a3b",
				APIKey:   fakeKey,
				Endpoint: srv.URL,
				Redactor: coreapi.NewRedactor(fakeKey),
			})
			if err != nil {
				t.Fatalf("init failed: %v", err)
			}
			_, err = firstRespText(t, llm, context.Background(), &adkmodel.LLMRequest{
				Contents: []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)},
			})
			var pErr *agent.ProviderError
			if !errors.As(err, &pErr) {
				t.Fatalf("expected *ProviderError, got %v", err)
			}
			if pErr.Kind != tc.wantKind {
				t.Fatalf("kind got %q want %q (err=%v)", pErr.Kind, tc.wantKind, err)
			}
			if tc.wantRA > 0 && pErr.RetryAfter != tc.wantRA {
				t.Fatalf("retryAfter got %s want %s", pErr.RetryAfter, tc.wantRA)
			}
			if strings.Contains(err.Error(), fakeKey) {
				t.Fatalf("secret leaked in error: %s", err.Error())
			}
		})
	}
}

func TestConfigAndRedactor_MultiProviderSecrets(t *testing.T) {
	aqKey := "AQ.FakeGeminiAuthKey_1234567890"
	gskKey := "gsk_FakeGroqSecretKey_1234567890"
	nvKey := "nvapi-FakeNvidiaSecret_1234567890"

	env := map[string]string{
		"GROQ_API_KEY":                gskKey,
		"GEMINI_API_KEY_2":            aqKey,
		"NVIDIA_API_KEY":              nvKey,
		"AGENT_TO_CORE_SHARED_SECRET": "a2c-secret-val",
		"CORE_TO_AGENT_SHARED_SECRET": "c2a-secret-val",
	}
	cfg, err := config.LoadFrom(func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	})
	if err != nil {
		t.Fatalf("LoadFrom error: %v", err)
	}
	if ready, missing := cfg.IsReady(); !ready {
		t.Fatalf("expected ready with Groq/Gemini2/Nvidia configured, missing=%v", missing)
	}
	if cfg.EffectiveGeminiModel2() != "gemini-3.5-flash-lite" {
		t.Fatalf("unexpected default GeminiModel2: %q", cfg.EffectiveGeminiModel2())
	}
	if cfg.GroqModel != "qwen/qwen3.8-27b" || cfg.NvidiaModel != "nvidia/nemotron-3.5-lightning-30b-a3b" {
		t.Fatalf("unexpected default models: groq=%q nvidia=%q", cfg.GroqModel, cfg.NvidiaModel)
	}
	for _, secret := range []string{aqKey, gskKey, nvKey} {
		if strings.Contains(cfg.String(), secret) {
			t.Fatalf("Config.String leaked secret")
		}
		if strings.Contains(coreapi.RedactString("err "+secret), secret) {
			t.Fatalf("default RedactString regex failed to scrub key prefix")
		}
	}
}
