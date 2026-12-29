package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	adkmodel "google.golang.org/adk/model"
	"google.golang.org/genai"

	"solvio-agent/internal/coreapi"
)

const (
	maxOpenAIResponseBytes = 4 << 20 // 4 MiB safety cap
	defaultOpenAITopP      = 0.95
)

// OpenAICompatConfig configures an OpenAI Chat Completions-compatible provider
// (Groq, NVIDIA NIM, or local httptest mocks).
type OpenAICompatConfig struct {
	Name                   string
	Model                  string
	APIKey                 string
	Endpoint               string
	Temperature            float64
	TopP                   float64
	MaxTokens              int
	UseMaxCompletionTokens bool
	ExtraBody              map[string]any
	HTTPClient             *http.Client
	Redactor               *coreapi.Redactor
}

// OpenAICompatLLM adapts an OpenAI Chat Completions endpoint to adkmodel.LLM.
// Supports bidirectional conversion of system instructions, multi-turn history,
// JSON Schema tool declarations, tool_calls, and role:"tool" function responses.
type OpenAICompatLLM struct {
	cfg    OpenAICompatConfig
	client *http.Client
}

// NewOpenAICompatLLM constructs a new OpenAI-compatible ADK LLM adapter.
func NewOpenAICompatLLM(cfg OpenAICompatConfig) (*OpenAICompatLLM, error) {
	if strings.TrimSpace(cfg.Name) == "" {
		return nil, fmt.Errorf("provider name is required")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, fmt.Errorf("provider %s: model is required", cfg.Name)
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, fmt.Errorf("provider %s: API key is required", cfg.Name)
	}
	if strings.TrimSpace(cfg.Endpoint) == "" {
		return nil, fmt.Errorf("provider %s: endpoint is required", cfg.Name)
	}
	if cfg.TopP <= 0 || cfg.TopP > 1 {
		cfg.TopP = defaultOpenAITopP
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = 2048
	}
	if cfg.Redactor == nil {
		cfg.Redactor = coreapi.NewRedactor(cfg.APIKey)
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{
			Transport: &http.Transport{
				Proxy: http.ProxyFromEnvironment,
				DialContext: (&net.Dialer{
					Timeout:   5 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				TLSHandshakeTimeout:   5 * time.Second,
				ResponseHeaderTimeout: 25 * time.Second,
				MaxIdleConnsPerHost:   4,
				IdleConnTimeout:       60 * time.Second,
			},
		}
	}
	return &OpenAICompatLLM{cfg: cfg, client: client}, nil
}

// Name returns the configured provider name.
func (o *OpenAICompatLLM) Name() string {
	return o.cfg.Name
}

// GenerateContent calls the OpenAI-compatible chat/completions endpoint once
// (stream:false) and yields the resulting non-partial adkmodel.LLMResponse.
func (o *OpenAICompatLLM) GenerateContent(ctx context.Context, req *adkmodel.LLMRequest, _ bool) iter.Seq2[*adkmodel.LLMResponse, error] {
	return func(yield func(*adkmodel.LLMResponse, error) bool) {
		resp, err := o.generateOnce(ctx, req)
		if err != nil {
			yield(nil, err)
			return
		}
		yield(resp, nil)
	}
}

func (o *OpenAICompatLLM) generateOnce(ctx context.Context, req *adkmodel.LLMRequest) (*adkmodel.LLMResponse, error) {
	if req == nil {
		return nil, newProviderError(o.cfg.Name, ErrKindBadRequest, 0, 0, "empty LLM request")
	}

	payload := o.buildPayload(req)
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, newProviderError(o.cfg.Name, ErrKindBadRequest, 0, 0, o.cfg.Redactor.RedactString(fmt.Sprintf("failed to encode request: %v", err)))
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, o.cfg.Endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, newProviderError(o.cfg.Name, ErrKindNetwork, 0, 0, o.cfg.Redactor.RedactString(fmt.Sprintf("failed to build request: %v", err)))
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+o.cfg.APIKey)

	httpResp, err := o.client.Do(httpReq)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, newProviderError(o.cfg.Name, ErrKindTimeout, 0, 0, "provider request timed out")
		}
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return nil, ctx.Err()
		}
		return nil, newProviderError(o.cfg.Name, ErrKindNetwork, 0, 0, o.cfg.Redactor.RedactString(err.Error()))
	}
	defer httpResp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(httpResp.Body, maxOpenAIResponseBytes+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, newProviderError(o.cfg.Name, ErrKindTimeout, httpResp.StatusCode, 0, "provider response read timed out")
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, ctx.Err()
		}
		return nil, newProviderError(o.cfg.Name, ErrKindNetwork, httpResp.StatusCode, 0, o.cfg.Redactor.RedactString(err.Error()))
	}
	if len(respBytes) > maxOpenAIResponseBytes {
		return nil, newProviderError(o.cfg.Name, ErrKindInvalidResponse, httpResp.StatusCode, 0, "provider response exceeded 4 MiB limit")
	}

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		retryAfter := parseRetryAfter(httpResp.Header.Get("Retry-After"))
		return nil, classifyProviderHTTPError(o.cfg.Name, httpResp.StatusCode, retryAfter, string(respBytes), o.cfg.Redactor)
	}

	var parsed openAIChatResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, newProviderError(o.cfg.Name, ErrKindInvalidResponse, httpResp.StatusCode, 0, o.cfg.Redactor.RedactString(fmt.Sprintf("malformed JSON response: %v", err)))
	}
	if parsed.Error != nil && (strings.TrimSpace(parsed.Error.Message) != "" || strings.TrimSpace(parsed.Error.CodeString()) != "") {
		rawErr := parsed.Error.CodeString() + " " + parsed.Error.Message
		return nil, classifyProviderHTTPError(o.cfg.Name, parsed.Error.HTTPStatusOr(http.StatusBadGateway), 0, rawErr, o.cfg.Redactor)
	}
	if len(parsed.Choices) == 0 {
		return nil, newProviderError(o.cfg.Name, ErrKindEmptyResponse, httpResp.StatusCode, 0, "provider returned zero choices")
	}

	choice := parsed.Choices[0]
	parts, err := o.convertAssistantMessage(choice.Message)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		if strings.EqualFold(choice.FinishReason, "length") {
			return nil, newProviderError(o.cfg.Name, ErrKindInvalidResponse, httpResp.StatusCode, 0, "provider exhausted token budget before emitting output")
		}
		return nil, newProviderError(o.cfg.Name, ErrKindEmptyResponse, httpResp.StatusCode, 0, "provider returned empty assistant message")
	}

	out := &adkmodel.LLMResponse{
		Content: &genai.Content{
			Role:  genai.RoleModel,
			Parts: parts,
		},
		ModelVersion: firstNonEmpty(parsed.Model, o.cfg.Model),
		FinishReason: mapOpenAIFinishReason(choice.FinishReason),
		TurnComplete: true,
	}
	if parsed.Usage != nil {
		out.UsageMetadata = &genai.GenerateContentResponseUsageMetadata{
			PromptTokenCount:     int32(parsed.Usage.PromptTokens),
			CandidatesTokenCount: int32(parsed.Usage.CompletionTokens),
			TotalTokenCount:      int32(parsed.Usage.TotalTokens),
		}
	}
	return out, nil
}

func (o *OpenAICompatLLM) buildPayload(req *adkmodel.LLMRequest) map[string]any {
	temp := o.cfg.Temperature
	topP := o.cfg.TopP
	if req.Config != nil {
		if req.Config.Temperature != nil {
			temp = float64(*req.Config.Temperature)
		}
		if req.Config.TopP != nil && *req.Config.TopP > 0 && *req.Config.TopP <= 1 {
			topP = float64(*req.Config.TopP)
		}
	}

	payload := map[string]any{
		"model":       o.cfg.Model,
		"messages":    buildOpenAIMessages(req),
		"temperature": temp,
		"top_p":       topP,
		"stream":      false,
	}
	if o.cfg.UseMaxCompletionTokens {
		payload["max_completion_tokens"] = o.cfg.MaxTokens
	} else {
		payload["max_tokens"] = o.cfg.MaxTokens
	}
	if req.Config != nil && len(req.Config.StopSequences) > 0 {
		payload["stop"] = req.Config.StopSequences
	}
	if tools := buildOpenAITools(req.Config); len(tools) > 0 {
		payload["tools"] = tools
		payload["tool_choice"] = "auto"
	}
	for k, v := range o.cfg.ExtraBody {
		if _, exists := payload[k]; !exists {
			payload[k] = v
		}
	}
	return payload
}

func (o *OpenAICompatLLM) convertAssistantMessage(msg openAIMessageOut) ([]*genai.Part, error) {
	parts := make([]*genai.Part, 0, len(msg.ToolCalls)+1)

	cleanText := stripThinkTags(msg.Content)
	if cleanText != "" {
		parts = append(parts, genai.NewPartFromText(cleanText))
	}

	for idx, tc := range msg.ToolCalls {
		fnName := strings.TrimSpace(tc.Function.Name)
		if fnName == "" {
			return nil, newProviderError(o.cfg.Name, ErrKindInvalidResponse, http.StatusOK, 0, "provider returned tool_call with empty function name")
		}
		rawArgs := strings.TrimSpace(tc.Function.Arguments)
		args := map[string]any{}
		if rawArgs != "" {
			if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
				return nil, newProviderError(o.cfg.Name, ErrKindInvalidResponse, http.StatusOK, 0, fmt.Sprintf("provider returned malformed tool arguments for %s", fnName))
			}
		}
		callID := strings.TrimSpace(tc.ID)
		if callID == "" {
			callID = "call_" + strconv.Itoa(idx+1)
		}
		parts = append(parts, &genai.Part{
			FunctionCall: &genai.FunctionCall{
				ID:   callID,
				Name: fnName,
				Args: args,
			},
		})
	}
	return parts, nil
}

func buildOpenAIMessages(req *adkmodel.LLMRequest) []map[string]any {
	messages := make([]map[string]any, 0, len(req.Contents)+1)

	if req.Config != nil && req.Config.SystemInstruction != nil {
		if sysText := joinContentText(req.Config.SystemInstruction); sysText != "" {
			messages = append(messages, map[string]any{
				"role":    "system",
				"content": sysText,
			})
		}
	}

	callSeq := 0
	callIDsByName := make(map[string][]string)

	for _, c := range req.Contents {
		if c == nil || len(c.Parts) == 0 {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(c.Role))
		if role == "model" || role == "assistant" {
			var textBuf []string
			var toolCalls []map[string]any
			for _, p := range c.Parts {
				if p == nil || p.Thought {
					continue
				}
				if p.FunctionCall != nil {
					callSeq++
					callID := strings.TrimSpace(p.FunctionCall.ID)
					if callID == "" {
						callID = "call_" + strconv.Itoa(callSeq)
					}
					callIDsByName[p.FunctionCall.Name] = append(callIDsByName[p.FunctionCall.Name], callID)
					argsBytes, err := json.Marshal(nonNilMap(p.FunctionCall.Args))
					if err != nil {
						argsBytes = []byte("{}")
					}
					toolCalls = append(toolCalls, map[string]any{
						"id":   callID,
						"type": "function",
						"function": map[string]any{
							"name":      p.FunctionCall.Name,
							"arguments": string(argsBytes),
						},
					})
					continue
				}
				if p.Text != "" {
					textBuf = append(textBuf, p.Text)
				}
			}
			if len(toolCalls) == 0 && len(textBuf) == 0 {
				continue
			}
			msg := map[string]any{
				"role": "assistant",
			}
			if len(textBuf) > 0 {
				msg["content"] = strings.Join(textBuf, "\n")
			} else if len(toolCalls) > 0 {
				msg["content"] = nil
			}
			if len(toolCalls) > 0 {
				msg["tool_calls"] = toolCalls
			}
			messages = append(messages, msg)
			continue
		}

		// User or tool response turn.
		var textBuf []string
		for _, p := range c.Parts {
			if p == nil || p.Thought {
				continue
			}
			if p.FunctionResponse != nil {
				callID := strings.TrimSpace(p.FunctionResponse.ID)
				if callID == "" {
					queue := callIDsByName[p.FunctionResponse.Name]
					if len(queue) > 0 {
						callID = queue[0]
						callIDsByName[p.FunctionResponse.Name] = queue[1:]
					} else {
						callSeq++
						callID = "call_" + strconv.Itoa(callSeq)
					}
				}
				respBytes, err := json.Marshal(nonNilMap(p.FunctionResponse.Response))
				if err != nil {
					respBytes = []byte("{}")
				}
				messages = append(messages, map[string]any{
					"role":         "tool",
					"tool_call_id": callID,
					"content":      string(respBytes),
				})
				continue
			}
			if p.Text != "" {
				textBuf = append(textBuf, p.Text)
			}
		}
		if len(textBuf) > 0 {
			messages = append(messages, map[string]any{
				"role":    "user",
				"content": strings.Join(textBuf, "\n"),
			})
		}
	}

	return messages
}

func buildOpenAITools(cfg *genai.GenerateContentConfig) []map[string]any {
	if cfg == nil || len(cfg.Tools) == 0 {
		return nil
	}
	var out []map[string]any
	for _, tool := range cfg.Tools {
		if tool == nil {
			continue
		}
		for _, fd := range tool.FunctionDeclarations {
			if fd == nil || strings.TrimSpace(fd.Name) == "" {
				continue
			}
			var params any
			switch {
			case fd.ParametersJsonSchema != nil:
				params = fd.ParametersJsonSchema
			case fd.Parameters != nil:
				params = genaiSchemaToJSONSchema(fd.Parameters)
			default:
				params = map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				}
			}
			out = append(out, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        fd.Name,
					"description": fd.Description,
					"parameters":  params,
				},
			})
		}
	}
	return out
}

func genaiSchemaToJSONSchema(s *genai.Schema) map[string]any {
	if s == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	m := make(map[string]any)
	if s.Type != "" {
		m["type"] = strings.ToLower(string(s.Type))
	}
	if s.Description != "" {
		m["description"] = s.Description
	}
	if len(s.Enum) > 0 {
		m["enum"] = s.Enum
	}
	if len(s.Required) > 0 {
		m["required"] = s.Required
	}
	if len(s.Properties) > 0 {
		props := make(map[string]any, len(s.Properties))
		for k, v := range s.Properties {
			props[k] = genaiSchemaToJSONSchema(v)
		}
		m["properties"] = props
	}
	if s.Items != nil {
		m["items"] = genaiSchemaToJSONSchema(s.Items)
	}
	return m
}

func joinContentText(c *genai.Content) string {
	if c == nil {
		return ""
	}
	var parts []string
	for _, p := range c.Parts {
		if p != nil && !p.Thought && strings.TrimSpace(p.Text) != "" {
			parts = append(parts, p.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// stripThinkTags removes <think>...</think> reasoning blocks emitted by Qwen/Nemotron
// models so reasoning tokens never pollute assistant text or terminal summaries.
func stripThinkTags(s string) string {
	out := s
	for {
		lower := strings.ToLower(out)
		start := strings.Index(lower, "<think>")
		if start < 0 {
			break
		}
		endRel := strings.Index(lower[start+7:], "</think>")
		if endRel < 0 {
			out = out[:start]
			break
		}
		out = out[:start] + out[start+7+endRel+8:]
	}
	return strings.TrimSpace(out)
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func mapOpenAIFinishReason(reason string) genai.FinishReason {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "stop", "tool_calls", "function_call":
		return genai.FinishReasonStop
	case "length":
		return genai.FinishReasonMaxTokens
	case "content_filter":
		return genai.FinishReasonSafety
	default:
		return genai.FinishReasonUnspecified
	}
}

type openAIChatResponse struct {
	Model   string         `json:"model"`
	Choices []openAIChoice `json:"choices"`
	Usage   *openAIUsage   `json:"usage"`
	Error   *openAIError   `json:"error"`
}

type openAIChoice struct {
	Message      openAIMessageOut `json:"message"`
	FinishReason string           `json:"finish_reason"`
}

type openAIMessageOut struct {
	Role      string           `json:"role"`
	Content   string           `json:"content"`
	ToolCalls []openAIToolCall `json:"tool_calls"`
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIFunctionCall `json:"function"`
}

type openAIFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAIUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type openAIError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    any    `json:"code"`
}

func (e *openAIError) CodeString() string {
	if e == nil || e.Code == nil {
		return ""
	}
	return fmt.Sprint(e.Code)
}

func (e *openAIError) HTTPStatusOr(fallback int) int {
	if e == nil {
		return fallback
	}
	if n, err := strconv.Atoi(strings.TrimSpace(e.CodeString())); err == nil && n >= 400 && n <= 599 {
		return n
	}
	return fallback
}
