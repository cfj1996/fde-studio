package brain

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

// StreamDelta represents an incremental streaming chunk emitted by an LLMProvider.
type StreamDelta struct {
	Content      string `json:"content,omitempty"`
	FinishReason string `json:"finish_reason,omitempty"`
}

// ChatMessage is the provider-agnostic message passed to LLMProvider.StreamChat.
type ChatMessage struct {
	Role       string                 `json:"role"`
	Content    string                 `json:"content"`
	ToolCallID string                 `json:"tool_call_id,omitempty"`
	ToolName   string                 `json:"name,omitempty"`
	ToolCalls  []store.ToolCallRecord `json:"tool_calls,omitempty"`
}

// ToolSpec describes a callable MCP tool exposed to the LLM.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// ChatRequest carries the full prompt, tools, and decoding parameters for a single LLM turn.
type ChatRequest struct {
	Model       string        `json:"model"`
	Messages    []ChatMessage `json:"messages"`
	Tools       []ToolSpec    `json:"tools,omitempty"`
	Temperature *float64      `json:"temperature,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
}

// TokenUsage reports prompt/completion token accounting if provided by the model backend.
type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens,omitempty"`
	CompletionTokens int `json:"completion_tokens,omitempty"`
	TotalTokens      int `json:"total_tokens,omitempty"`
}

// ChatResponse is the assembled response after a streaming LLM turn completes.
type ChatResponse struct {
	Content      string                 `json:"content"`
	ToolCalls    []store.ToolCallRecord `json:"tool_calls,omitempty"`
	FinishReason string                 `json:"finish_reason,omitempty"`
	Usage        TokenUsage             `json:"usage,omitempty"`
}

// LLMProvider abstracts any streaming chat completion backend (OpenAI-compatible, mock, etc.).
type LLMProvider interface {
	StreamChat(ctx context.Context, req ChatRequest, onDelta func(StreamDelta)) (*ChatResponse, error)
}

// OpenAICompatConfig configures OpenAICompatProvider.
type OpenAICompatConfig struct {
	BaseURL      string
	APIKey       string
	DefaultModel string
	HTTPClient   *http.Client
	ExtraHeaders map[string]string
}

// OpenAICompatProvider is a real OpenAI-compatible Server-Sent Events (/chat/completions) HTTP client.
type OpenAICompatProvider struct {
	endpoint     string
	apiKey       string
	defaultModel string
	httpClient   *http.Client
	extraHeaders map[string]string
}

// NewOpenAICompatProvider constructs a streaming OpenAI-compatible provider.
func NewOpenAICompatProvider(cfg OpenAICompatConfig) (*OpenAICompatProvider, error) {
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		return nil, errors.New("brain: OpenAICompatProvider BaseURL is required")
	}
	base = strings.TrimRight(base, "/")
	endpoint := base
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint += "/chat/completions"
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 2 * time.Minute}
	}
	model := strings.TrimSpace(cfg.DefaultModel)
	if model == "" {
		model = "gpt-4o-mini"
	}
	hdrs := make(map[string]string, len(cfg.ExtraHeaders))
	for k, v := range cfg.ExtraHeaders {
		hdrs[k] = v
	}
	return &OpenAICompatProvider{
		endpoint:     endpoint,
		apiKey:       strings.TrimSpace(cfg.APIKey),
		defaultModel: model,
		httpClient:   hc,
		extraHeaders: hdrs,
	}, nil
}

type openAIRequest struct {
	Model       string          `json:"model"`
	Messages    []openAIMessage `json:"messages"`
	Tools       []openAITool    `json:"tools,omitempty"`
	Stream      bool            `json:"stream"`
	Temperature *float64        `json:"temperature,omitempty"`
	MaxTokens   int             `json:"max_tokens,omitempty"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    string           `json:"content"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	Name       string           `json:"name,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
}

type openAITool struct {
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type openAIToolCall struct {
	Index    int                `json:"index,omitempty"`
	ID       string             `json:"id,omitempty"`
	Type     string             `json:"type,omitempty"`
	Function openAIFunctionCall `json:"function"`
}

type openAIFunctionCall struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type openAIStreamChunk struct {
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role      string           `json:"role,omitempty"`
			Content   string           `json:"content,omitempty"`
			ToolCalls []openAIToolCall `json:"tool_calls,omitempty"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason,omitempty"`
	} `json:"choices"`
	Usage *TokenUsage `json:"usage,omitempty"`
}

// StreamChat calls POST /chat/completions with stream=true, emitting incremental content deltas
// via onDelta and assembling streamed tool_calls chunks into ChatResponse.
func (p *OpenAICompatProvider) StreamChat(ctx context.Context, req ChatRequest, onDelta func(StreamDelta)) (*ChatResponse, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = p.defaultModel
	}

	msgs := make([]openAIMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		om := openAIMessage{
			Role:       m.Role,
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
			Name:       m.ToolName,
		}
		if len(m.ToolCalls) > 0 {
			om.ToolCalls = make([]openAIToolCall, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				argBytes, _ := json.Marshal(tc.Arguments)
				if len(argBytes) == 0 || string(argBytes) == "null" {
					argBytes = []byte("{}")
				}
				om.ToolCalls = append(om.ToolCalls, openAIToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: openAIFunctionCall{
						Name:      tc.Name,
						Arguments: string(argBytes),
					},
				})
			}
		}
		msgs = append(msgs, om)
	}

	var tools []openAITool
	if len(req.Tools) > 0 {
		tools = make([]openAITool, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, openAITool{
				Type: "function",
				Function: openAIFunction{
					Name:        t.Name,
					Description: t.Description,
					Parameters:  params,
				},
			})
		}
	}

	payload := openAIRequest{
		Model:       model,
		Messages:    msgs,
		Tools:       tools,
		Stream:      true,
		Temperature: req.Temperature,
		MaxTokens:   req.MaxTokens,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("brain: marshal openai request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("brain: build openai request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}
	for k, v := range p.extraHeaders {
		httpReq.Header.Set(k, v)
	}

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("brain: openai http request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return nil, fmt.Errorf("brain: openai returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	var (
		contentBuf   strings.Builder
		finishReason string
		usage        TokenUsage
	)
	type toolAcc struct {
		id      string
		name    string
		argsBuf strings.Builder
	}
	toolAccum := make(map[int]*toolAcc)

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return nil, fmt.Errorf("brain: decode openai SSE chunk: %w", err)
		}
		if chunk.Usage != nil {
			usage = *chunk.Usage
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		ch := chunk.Choices[0]
		if ch.Delta.Content != "" {
			contentBuf.WriteString(ch.Delta.Content)
			if onDelta != nil {
				onDelta(StreamDelta{Content: ch.Delta.Content})
			}
		}
		for _, tc := range ch.Delta.ToolCalls {
			acc, ok := toolAccum[tc.Index]
			if !ok {
				acc = &toolAcc{}
				toolAccum[tc.Index] = acc
			}
			if tc.ID != "" {
				acc.id = tc.ID
			}
			if tc.Function.Name != "" {
				acc.name = tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				acc.argsBuf.WriteString(tc.Function.Arguments)
			}
		}
		if ch.FinishReason != "" {
			finishReason = ch.FinishReason
			if onDelta != nil {
				onDelta(StreamDelta{FinishReason: finishReason})
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("brain: read openai SSE stream: %w", err)
	}

	indices := make([]int, 0, len(toolAccum))
	for idx := range toolAccum {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	toolCalls := make([]store.ToolCallRecord, 0, len(indices))
	for _, idx := range indices {
		acc := toolAccum[idx]
		args := map[string]any{}
		rawArgs := strings.TrimSpace(acc.argsBuf.String())
		if rawArgs != "" {
			if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
				return nil, fmt.Errorf("brain: decode tool %q arguments JSON: %w", acc.name, err)
			}
		}
		id := acc.id
		if id == "" {
			id = fmt.Sprintf("call_%d", idx)
		}
		toolCalls = append(toolCalls, store.ToolCallRecord{
			ID:        id,
			Name:      acc.name,
			Arguments: args,
		})
	}

	return &ChatResponse{
		Content:      contentBuf.String(),
		ToolCalls:    toolCalls,
		FinishReason: finishReason,
		Usage:        usage,
	}, nil
}

// MockTurn defines a single deterministic response step for MockLLMProvider.
type MockTurn struct {
	Chunks       []string
	ChunkDelay   time.Duration
	ToolCalls    []store.ToolCallRecord
	FinishReason string
	Err          error
}

// MockLLMProvider is a deterministic, concurrency-safe LLMProvider for unit and integration tests.
type MockLLMProvider struct {
	mu       sync.Mutex
	turns    []MockTurn
	handler  func(ctx context.Context, req ChatRequest, onDelta func(StreamDelta)) (*ChatResponse, error)
	requests []ChatRequest
}

// NewMockLLMProvider creates a MockLLMProvider scripted with ordered MockTurns.
func NewMockLLMProvider(turns ...MockTurn) *MockLLMProvider {
	return &MockLLMProvider{turns: append([]MockTurn(nil), turns...)}
}

// NewMockLLMProviderFunc creates a MockLLMProvider backed by a custom function.
func NewMockLLMProviderFunc(fn func(ctx context.Context, req ChatRequest, onDelta func(StreamDelta)) (*ChatResponse, error)) *MockLLMProvider {
	return &MockLLMProvider{handler: fn}
}

// Requests returns a snapshot of all ChatRequests received by the mock provider.
func (m *MockLLMProvider) Requests() []ChatRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ChatRequest, len(m.requests))
	copy(out, m.requests)
	return out
}

// StreamChat replays the next configured MockTurn or invokes the custom handler.
func (m *MockLLMProvider) StreamChat(ctx context.Context, req ChatRequest, onDelta func(StreamDelta)) (*ChatResponse, error) {
	m.mu.Lock()
	m.requests = append(m.requests, req)
	fn := m.handler
	var turn MockTurn
	hasTurn := false
	if fn == nil && len(m.turns) > 0 {
		turn = m.turns[0]
		m.turns = m.turns[1:]
		hasTurn = true
	}
	m.mu.Unlock()

	if fn != nil {
		return fn(ctx, req, onDelta)
	}
	if !hasTurn {
		return &ChatResponse{Content: "", FinishReason: "stop"}, nil
	}
	if turn.Err != nil {
		return nil, turn.Err
	}

	var buf strings.Builder
	for _, chunk := range turn.Chunks {
		if turn.ChunkDelay > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(turn.ChunkDelay):
			}
		}
		buf.WriteString(chunk)
		if onDelta != nil {
			onDelta(StreamDelta{Content: chunk})
		}
	}
	fr := turn.FinishReason
	if fr == "" {
		if len(turn.ToolCalls) > 0 {
			fr = "tool_calls"
		} else {
			fr = "stop"
		}
	}
	if onDelta != nil {
		onDelta(StreamDelta{FinishReason: fr})
	}
	return &ChatResponse{
		Content:      buf.String(),
		ToolCalls:    turn.ToolCalls,
		FinishReason: fr,
	}, nil
}
