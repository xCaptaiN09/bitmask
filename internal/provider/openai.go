package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

const defaultOpenAIBaseURL = "https://api.openai.com"

// OpenAIConfig configures the OpenAI-compatible /v1/chat/completions SSE client.
// Wire mapping stays isolated here so a /v1/responses adapter can sit beside it later.
type OpenAIConfig struct {
	BaseURL              string
	Auth                 AuthProvider
	HTTPClient           *http.Client
	EnablePromptCacheKey *bool      // overrides caps.SupportsPromptCacheKey when non-nil
	EnableStreamOptions  *bool      // overrides caps.SupportsStreamOptions when non-nil
	ModelCapsOverride    *ModelCaps // optional explicit capability/pricing override
}

// OpenAIChatClient streams /v1/chat/completions responses with deterministic prefix layout.
type OpenAIChatClient struct {
	baseURL              string
	auth                 AuthProvider
	httpClient           *http.Client
	enablePromptCacheKey *bool
	enableStreamOptions  *bool
	capsOverride         *ModelCaps
}

// NewOpenAIChatClient constructs an OpenAI-compatible Chat Completions SSE provider.
func NewOpenAIChatClient(cfg OpenAIConfig) *OpenAIChatClient {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = defaultOpenAIBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	return &OpenAIChatClient{
		baseURL:              baseURL,
		auth:                 cfg.Auth,
		httpClient:           client,
		enablePromptCacheKey: cfg.EnablePromptCacheKey,
		enableStreamOptions:  cfg.EnableStreamOptions,
		capsOverride:         cfg.ModelCapsOverride,
	}
}

// Name returns the provider identifier.
func (c *OpenAIChatClient) Name() string { return "openai" }

// Capabilities returns configured or table-derived capabilities for model.
func (c *OpenAIChatClient) Capabilities(model string) ModelCaps {
	if c.capsOverride != nil {
		return *c.capsOverride
	}
	return LookupModelCaps("openai", model)
}

type openAITool struct {
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIToolCallFunc `json:"function"`
}

type openAIToolCallFunc struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAIMessage struct {
	Role             string           `json:"role"`
	Content          any              `json:"content,omitempty"`
	ReasoningContent string           `json:"reasoning_content,omitempty"`
	ToolCalls        []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string           `json:"tool_call_id,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

// openAIContentPart is one element of a multipart user content array
// (used only when the message contains images).
type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
	File     *openAIFilePart `json:"file,omitempty"`
}

type openAIFilePart struct {
	Filename string `json:"filename"`
	FileData string `json:"file_data"`
}

type openAIStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// openAIRequest orders immutable prefix fields strictly before per-request tail
// fields so tools -> messages stay byte-prefix stable across turns.
type openAIRequest struct {
	Tools           []openAITool         `json:"tools"`
	Messages        []openAIMessage      `json:"messages"`
	Model           string               `json:"model"`
	MaxTokens       int                  `json:"max_tokens,omitempty"`
	Stream          bool                 `json:"stream"`
	StreamOptions   *openAIStreamOptions `json:"stream_options,omitempty"`
	PromptCacheKey  string               `json:"prompt_cache_key,omitempty"`
	ReasoningEffort string               `json:"reasoning_effort,omitempty"`
}

// BuildOpenAIChatBody encodes the exact deterministic HTTP JSON payload sent to /v1/chat/completions.
func BuildOpenAIChatBody(req StreamRequest, caps ModelCaps, enableCacheKey, enableStreamOpts bool) ([]byte, error) {
	model := resolveModel(req)
	if strings.TrimSpace(model) == "" {
		return nil, errors.New("openai request missing model")
	}

	tools := make([]openAITool, 0, len(req.Rendered.Canonical.Tools))
	for _, t := range req.Rendered.Canonical.Tools {
		schema, err := compactJSONObject(t.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("openai tool %q schema: %w", t.Name, err)
		}
		tools = append(tools, openAITool{
			Type: "function",
			Function: openAIFunction{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  schema,
			},
		})
	}

	messages := make([]openAIMessage, 0, len(req.Rendered.Canonical.System)+len(req.Rendered.Canonical.Messages))
	for _, sys := range req.Rendered.Canonical.System {
		text := sys.Text
		messages = append(messages, openAIMessage{Role: "system", Content: &text})
	}

	for _, m := range req.Rendered.Canonical.Messages {
		switch m.Role {
		case session.RoleUser:
			var textParts []string
			var contentParts []openAIContentPart
			hasImage := false
			for _, b := range m.Content {
				switch b.Type {
				case session.BlockText:
					textParts = append(textParts, b.Text)
					contentParts = append(contentParts, openAIContentPart{Type: "text", Text: b.Text})
				case session.BlockImage:
					hasImage = true
					contentParts = append(contentParts, openAIContentPart{
						Type:     "image_url",
						ImageURL: &openAIImageURL{URL: "data:" + b.MediaType + ";base64," + b.ImageData},
					})
				case session.BlockDocument:
					hasImage = true
					contentParts = append(contentParts, openAIContentPart{
						Type: "file",
						File: &openAIFilePart{Filename: b.Name, FileData: "data:" + b.MediaType + ";base64," + b.ImageData},
					})
				case session.BlockToolResult:
					content := b.Content
					messages = append(messages, openAIMessage{
						Role:       "tool",
						Content:    &content,
						ToolCallID: b.ToolUseID,
					})
				}
			}
			if hasImage {
				messages = append(messages, openAIMessage{Role: "user", Content: contentParts})
			} else if len(textParts) > 0 {
				joined := strings.Join(textParts, "\n")
				messages = append(messages, openAIMessage{Role: "user", Content: &joined})
			}

		case session.RoleAssistant:
			var textParts []string
			var reasoningParts []string
			var calls []openAIToolCall
			for _, b := range m.Content {
				switch b.Type {
				case session.BlockText:
					textParts = append(textParts, b.Text)
				case session.BlockThinking:
					if b.Thinking != "" {
						reasoningParts = append(reasoningParts, b.Thinking)
					}
				case session.BlockToolUse:
					in, err := compactJSONObject(b.Input)
					if err != nil {
						return nil, fmt.Errorf("openai tool_use %q input: %w", b.ID, err)
					}
					calls = append(calls, openAIToolCall{
						ID:   b.ID,
						Type: "function",
						Function: openAIToolCallFunc{
							Name:      b.Name,
							Arguments: string(in),
						},
					})
				case session.BlockRedactedThinking:
					// Anthropic-specific opaque block; omit on OpenAI Chat Completions replay.
				}
			}
			msg := openAIMessage{
				Role:             "assistant",
				ReasoningContent: strings.Join(reasoningParts, "\n"),
				ToolCalls:        calls,
			}
			if len(textParts) > 0 || len(calls) == 0 {
				joined := strings.Join(textParts, "\n")
				msg.Content = &joined
			}
			messages = append(messages, msg)
		}
	}

	var streamOpts *openAIStreamOptions
	if enableStreamOpts {
		streamOpts = &openAIStreamOptions{IncludeUsage: true}
	}
	cacheKey := ""
	if enableCacheKey {
		cacheKey = resolvePromptCacheKey(req)
	}
	effort := ""
	if e := strings.TrimSpace(req.Effort); e != "" && caps.SupportsEffort {
		effort = e
	}

	wire := openAIRequest{
		Tools:           tools,
		Messages:        messages,
		Model:           model,
		MaxTokens:       resolveMaxTokens(req, caps),
		Stream:          true,
		StreamOptions:   streamOpts,
		PromptCacheKey:  cacheKey,
		ReasoningEffort: effort,
	}
	return marshalCanonicalJSON(wire)
}

// Stream sends a streaming Chat Completions request and normalizes events and usage.
func (c *OpenAIChatClient) Stream(ctx context.Context, req StreamRequest, onEvent func(StreamEvent) error) (StreamResult, error) {
	if c.auth == nil {
		return StreamResult{}, errors.New("openai client missing AuthProvider")
	}
	model := resolveModel(req)
	caps := c.Capabilities(model)

	useCacheKey := caps.SupportsPromptCacheKey
	if c.enablePromptCacheKey != nil {
		useCacheKey = *c.enablePromptCacheKey
	}
	useStreamOpts := caps.SupportsStreamOptions
	if c.enableStreamOptions != nil {
		useStreamOpts = *c.enableStreamOptions
	}

	body, err := BuildOpenAIChatBody(req, caps, useCacheKey, useStreamOpts)
	if err != nil {
		return StreamResult{}, err
	}
	estimatedIn := req.EstimatedInputTokens
	if estimatedIn <= 0 {
		estimatedIn = EstimateInputTokens(body)
	}

	url := endpointURL(c.baseURL, "/v1/chat/completions")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return StreamResult{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if err := c.auth.Apply(ctx, httpReq); err != nil {
		return StreamResult{}, fmt.Errorf("openai auth: %w", err)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return StreamResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return StreamResult{}, fmt.Errorf("openai HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	return parseOpenAISSE(ctx, resp.Body, model, estimatedIn, caps.Pricing, onEvent)
}

type openAIStreamChunk struct {
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content          string                  `json:"content"`
			ReasoningContent string                  `json:"reasoning_content"`
			ToolCalls        []openAIStreamToolDelta `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *openAIUsage `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type openAIStreamToolDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAIUsage struct {
	PromptTokens         int `json:"prompt_tokens"`
	CompletionTokens     int `json:"completion_tokens"`
	PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"` // DeepSeek / compatible relays
	PromptTokensDetails  *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

type openAIToolState struct {
	id      string
	name    string
	args    strings.Builder
	started bool
}

func parseOpenAISSE(ctx context.Context, body io.ReadCloser, defaultModel string, estimatedIn int, pricing Pricing, onEvent func(StreamEvent) error) (StreamResult, error) {
	emit := func(ev StreamEvent) error {
		if onEvent == nil {
			return nil
		}
		return onEvent(ev)
	}

	model := defaultModel
	stopReason := ""
	var textBuf strings.Builder
	var reasoningBuf strings.Builder
	toolStates := make(map[int]*openAIToolState)
	var usage Usage

	err := readSSE(ctx, body, func(ev sseEvent) error {
		if strings.TrimSpace(ev.Data) == "" {
			return nil
		}
		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(ev.Data), &chunk); err != nil {
			return fmt.Errorf("openai stream chunk: %w", err)
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return fmt.Errorf("openai stream error (%s): %s", chunk.Error.Type, chunk.Error.Message)
		}
		if chunk.Model != "" {
			model = chunk.Model
		}

		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				stopReason = choice.FinishReason
			}
			if choice.Delta.ReasoningContent != "" {
				reasoningBuf.WriteString(choice.Delta.ReasoningContent)
				if err := emit(StreamEvent{Type: EventThinkingDelta, Thinking: choice.Delta.ReasoningContent}); err != nil {
					return err
				}
			}
			if choice.Delta.Content != "" {
				textBuf.WriteString(choice.Delta.Content)
				if err := emit(StreamEvent{Type: EventTextDelta, Text: choice.Delta.Content}); err != nil {
					return err
				}
			}
			for _, tc := range choice.Delta.ToolCalls {
				st, ok := toolStates[tc.Index]
				if !ok {
					st = &openAIToolState{}
					toolStates[tc.Index] = st
				}
				if tc.ID != "" {
					st.id = tc.ID
				}
				if tc.Function.Name != "" {
					st.name += tc.Function.Name
				}
				if !st.started && (st.id != "" || st.name != "") {
					st.started = true
					if err := emit(StreamEvent{Type: EventToolUseStart, Index: tc.Index, ToolUseID: st.id, ToolName: st.name}); err != nil {
						return err
					}
				}
				if tc.Function.Arguments != "" {
					st.args.WriteString(tc.Function.Arguments)
					if err := emit(StreamEvent{Type: EventToolUseDelta, Index: tc.Index, ToolUseID: st.id, InputDelta: tc.Function.Arguments}); err != nil {
						return err
					}
				}
			}
		}

		if chunk.Usage != nil {
			cached := 0
			if chunk.Usage.PromptTokensDetails != nil && chunk.Usage.PromptTokensDetails.CachedTokens > 0 {
				cached = chunk.Usage.PromptTokensDetails.CachedTokens
			} else if chunk.Usage.PromptCacheHitTokens > 0 {
				cached = chunk.Usage.PromptCacheHitTokens
			}
			uncached := chunk.Usage.PromptTokens - cached
			if uncached < 0 {
				uncached = 0
			}
			usage.InputTokens = uncached
			usage.CacheReadTokens = cached
			usage.CacheWriteTokens = 0
			usage.OutputTokens = chunk.Usage.CompletionTokens
		}
		return nil
	})
	if err != nil {
		return StreamResult{}, err
	}

	var blocks []session.ContentBlock
	if reasoningBuf.Len() > 0 {
		blocks = append(blocks, session.ContentBlock{
			Type:     session.BlockThinking,
			Thinking: reasoningBuf.String(),
		})
	}
	if textBuf.Len() > 0 {
		blocks = append(blocks, session.ContentBlock{
			Type: session.BlockText,
			Text: textBuf.String(),
		})
	}

	indices := make([]int, 0, len(toolStates))
	for idx := range toolStates {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	for _, idx := range indices {
		st := toolStates[idx]
		if err := emit(StreamEvent{Type: EventToolUseStop, Index: idx, ToolUseID: st.id, ToolName: st.name}); err != nil {
			return StreamResult{}, err
		}
		compacted, err := compactJSONObject(json.RawMessage(st.args.String()))
		if err != nil {
			return StreamResult{}, fmt.Errorf("openai tool_call %q invalid JSON arguments: %w", st.name, err)
		}
		blocks = append(blocks, session.ContentBlock{
			Type:  session.BlockToolUse,
			ID:    st.id,
			Name:  st.name,
			Input: compacted,
		})
	}

	usage = ReconcileUsage(usage, estimatedIn, pricing)
	if err := emit(StreamEvent{Type: EventUsage, Usage: &usage}); err != nil {
		return StreamResult{}, err
	}
	if err := emit(StreamEvent{Type: EventDone, StopReason: stopReason}); err != nil {
		return StreamResult{}, err
	}
	return StreamResult{
		Blocks:     blocks,
		Usage:      usage,
		StopReason: stopReason,
		Model:      model,
	}, nil
}
