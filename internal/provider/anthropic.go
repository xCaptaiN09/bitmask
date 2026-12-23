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

const (
	defaultAnthropicBaseURL = "https://api.anthropic.com"
	defaultAnthropicVersion = "2023-06-01"
	maxErrorBodyBytes       = 8 * 1024
)

// AnthropicConfig configures the Anthropic-compatible Messages SSE client.
type AnthropicConfig struct {
	BaseURL                string
	APIVersion             string
	Auth                   AuthProvider
	HTTPClient             *http.Client
	UseRollingCacheControl bool       // fallback for Bedrock/relays rejecting root cache_control
	ModelCapsOverride      *ModelCaps // optional explicit capability/pricing override
}

// AnthropicClient streams /v1/messages responses with deterministic prefix layout.
type AnthropicClient struct {
	baseURL                string
	apiVersion             string
	auth                   AuthProvider
	httpClient             *http.Client
	useRollingCacheControl bool
	capsOverride           *ModelCaps
}

// NewAnthropicClient constructs an Anthropic-compatible SSE provider.
func NewAnthropicClient(cfg AnthropicConfig) *AnthropicClient {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = defaultAnthropicBaseURL
	}
	apiVersion := strings.TrimSpace(cfg.APIVersion)
	if apiVersion == "" {
		apiVersion = defaultAnthropicVersion
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	return &AnthropicClient{
		baseURL:                baseURL,
		apiVersion:             apiVersion,
		auth:                   cfg.Auth,
		httpClient:             client,
		useRollingCacheControl: cfg.UseRollingCacheControl,
		capsOverride:           cfg.ModelCapsOverride,
	}
}

// Name returns the provider identifier.
func (c *AnthropicClient) Name() string { return "anthropic" }

// Capabilities returns configured or table-derived capabilities for model.
func (c *AnthropicClient) Capabilities(model string) ModelCaps {
	if c.capsOverride != nil {
		return *c.capsOverride
	}
	return LookupModelCaps("anthropic", model)
}

type anthropicCacheControl struct {
	Type string `json:"type"`
}

type anthropicOutputConfig struct {
	Effort string `json:"effort,omitempty"`
}

// anthropicRequest orders immutable prefix fields strictly before per-request
// tail fields so tools -> system -> messages stay byte-prefix stable.
type anthropicRequest struct {
	Tools        []session.ToolDef      `json:"tools"`
	System       []session.TextBlock    `json:"system"`
	Messages     []anthropicMessage     `json:"messages"`
	Model        string                 `json:"model"`
	MaxTokens    int                    `json:"max_tokens"`
	Stream       bool                   `json:"stream"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
	OutputConfig *anthropicOutputConfig `json:"output_config,omitempty"`
}

type anthropicMessage struct {
	Role    session.Role   `json:"role"`
	Content []anthropicBlk `json:"content"`
}

type anthropicBlk struct {
	block        session.ContentBlock
	cacheControl *anthropicCacheControl
}

type anthropicTextWire struct {
	Type         session.BlockType      `json:"type"`
	Text         string                 `json:"text"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicThinkingWire struct {
	Type      session.BlockType `json:"type"`
	Thinking  string            `json:"thinking"`
	Signature string            `json:"signature,omitempty"`
}

type anthropicRedactedThinkingWire struct {
	Type session.BlockType `json:"type"`
	Data json.RawMessage   `json:"data"`
}

type anthropicToolUseWire struct {
	Type         session.BlockType      `json:"type"`
	ID           string                 `json:"id"`
	Name         string                 `json:"name"`
	Input        json.RawMessage        `json:"input"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicToolResultWire struct {
	Type         session.BlockType      `json:"type"`
	ToolUseID    string                 `json:"tool_use_id"`
	Content      string                 `json:"content"`
	IsError      bool                   `json:"is_error,omitempty"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type anthropicImageWire struct {
	Type   session.BlockType    `json:"type"`
	Source anthropicImageSource `json:"source"`
}

type anthropicDocumentWire struct {
	Type   session.BlockType    `json:"type"`
	Source anthropicImageSource `json:"source"`
	Title  string               `json:"title,omitempty"`
}

func (b anthropicBlk) MarshalJSON() ([]byte, error) {
	switch b.block.Type {
	case session.BlockText:
		return marshalCanonicalJSON(anthropicTextWire{
			Type:         b.block.Type,
			Text:         b.block.Text,
			CacheControl: b.cacheControl,
		})
	case session.BlockThinking:
		return marshalCanonicalJSON(anthropicThinkingWire{
			Type:      b.block.Type,
			Thinking:  b.block.Thinking,
			Signature: b.block.Signature,
		})
	case session.BlockRedactedThinking:
		if len(bytes.TrimSpace(b.block.Data)) == 0 {
			return nil, errors.New("redacted_thinking block missing data")
		}
		return marshalCanonicalJSON(anthropicRedactedThinkingWire{
			Type: b.block.Type,
			Data: b.block.Data,
		})
	case session.BlockToolUse:
		in, err := compactJSONObject(b.block.Input)
		if err != nil {
			return nil, fmt.Errorf("tool_use %q input: %w", b.block.ID, err)
		}
		return marshalCanonicalJSON(anthropicToolUseWire{
			Type:         b.block.Type,
			ID:           b.block.ID,
			Name:         b.block.Name,
			Input:        in,
			CacheControl: b.cacheControl,
		})
	case session.BlockToolResult:
		return marshalCanonicalJSON(anthropicToolResultWire{
			Type:         b.block.Type,
			ToolUseID:    b.block.ToolUseID,
			Content:      b.block.Content,
			IsError:      b.block.IsError,
			CacheControl: b.cacheControl,
		})
	case session.BlockImage:
		return marshalCanonicalJSON(anthropicImageWire{
			Type: b.block.Type,
			Source: anthropicImageSource{
				Type:      "base64",
				MediaType: b.block.MediaType,
				Data:      b.block.ImageData,
			},
		})
	case session.BlockDocument:
		return marshalCanonicalJSON(anthropicDocumentWire{
			Type: b.block.Type,
			Source: anthropicImageSource{
				Type:      "base64",
				MediaType: b.block.MediaType,
				Data:      b.block.ImageData,
			},
			Title: b.block.Name,
		})
	default:
		return nil, fmt.Errorf("unsupported anthropic content block type %q", b.block.Type)
	}
}

// BuildAnthropicBody encodes the exact deterministic HTTP JSON payload sent to /v1/messages.
func BuildAnthropicBody(req StreamRequest, useRolling bool, caps ModelCaps) ([]byte, error) {
	model := resolveModel(req)
	if strings.TrimSpace(model) == "" {
		return nil, errors.New("anthropic request missing model")
	}

	tools := req.Rendered.Canonical.Tools
	if tools == nil {
		tools = []session.ToolDef{}
	}
	system := req.Rendered.Canonical.System
	if system == nil {
		system = []session.TextBlock{}
	}
	msgs := make([]anthropicMessage, len(req.Rendered.Canonical.Messages))
	for i, m := range req.Rendered.Canonical.Messages {
		blks := make([]anthropicBlk, len(m.Content))
		for j, b := range m.Content {
			blks[j] = anthropicBlk{block: b}
		}
		msgs[i] = anthropicMessage{Role: m.Role, Content: blks}
	}

	ephemeral := &anthropicCacheControl{Type: "ephemeral"}
	var rootCache *anthropicCacheControl
	if !useRolling && caps.SupportsTopLevelCache {
		rootCache = ephemeral
	} else {
		applyRollingAnthropicBreakpoint(msgs, ephemeral)
	}

	var outCfg *anthropicOutputConfig
	if effort := strings.TrimSpace(req.Effort); effort != "" && caps.SupportsEffort {
		outCfg = &anthropicOutputConfig{Effort: effort}
	}

	wire := anthropicRequest{
		Tools:        tools,
		System:       system,
		Messages:     msgs,
		Model:        model,
		MaxTokens:    resolveMaxTokens(req, caps),
		Stream:       true,
		CacheControl: rootCache,
		OutputConfig: outCfg,
	}
	return marshalCanonicalJSON(wire)
}

func applyRollingAnthropicBreakpoint(msgs []anthropicMessage, cc *anthropicCacheControl) {
	for i := len(msgs) - 1; i >= 0; i-- {
		for j := len(msgs[i].Content) - 1; j >= 0; j-- {
			switch msgs[i].Content[j].block.Type {
			case session.BlockText, session.BlockToolResult, session.BlockToolUse:
				msgs[i].Content[j].cacheControl = cc
				return
			}
		}
	}
}

// Stream sends a streaming Messages API request and normalizes events and usage.
func (c *AnthropicClient) Stream(ctx context.Context, req StreamRequest, onEvent func(StreamEvent) error) (StreamResult, error) {
	if c.auth == nil {
		return StreamResult{}, errors.New("anthropic client missing AuthProvider")
	}
	model := resolveModel(req)
	caps := c.Capabilities(model)
	body, err := BuildAnthropicBody(req, c.useRollingCacheControl, caps)
	if err != nil {
		return StreamResult{}, err
	}
	estimatedIn := req.EstimatedInputTokens
	if estimatedIn <= 0 {
		estimatedIn = EstimateInputTokens(body)
	}

	url := endpointURL(c.baseURL, "/v1/messages")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return StreamResult{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", c.apiVersion)
	if err := c.auth.Apply(ctx, httpReq); err != nil {
		return StreamResult{}, fmt.Errorf("anthropic auth: %w", err)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return StreamResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return StreamResult{}, fmt.Errorf("anthropic HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	return parseAnthropicSSE(ctx, resp.Body, model, estimatedIn, caps.Pricing, onEvent)
}

type anthropicStreamMsgStart struct {
	Message struct {
		Model string              `json:"model"`
		Usage anthropicStartUsage `json:"usage"`
	} `json:"message"`
}

type anthropicStartUsage struct {
	InputTokens              int `json:"input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	OutputTokens             int `json:"output_tokens"`
}

type anthropicBlockStart struct {
	Index        int `json:"index"`
	ContentBlock struct {
		Type     session.BlockType `json:"type"`
		Text     string            `json:"text"`
		Thinking string            `json:"thinking"`
		Data     json.RawMessage   `json:"data"`
		ID       string            `json:"id"`
		Name     string            `json:"name"`
		Input    json.RawMessage   `json:"input"`
	} `json:"content_block"`
}

type anthropicBlockDelta struct {
	Index int `json:"index"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		Signature   string `json:"signature"`
		PartialJSON string `json:"partial_json"`
	} `json:"delta"`
}

type anthropicBlockStop struct {
	Index int `json:"index"`
}

type anthropicMsgDelta struct {
	Delta struct {
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
	Usage struct {
		InputTokens              *int `json:"input_tokens"`
		CacheCreationInputTokens *int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     *int `json:"cache_read_input_tokens"`
		OutputTokens             *int `json:"output_tokens"`
	} `json:"usage"`
}

type anthropicSSEError struct {
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type anthropicBlockState struct {
	blockType session.BlockType
	text      strings.Builder
	thinking  strings.Builder
	sig       strings.Builder
	data      json.RawMessage
	toolID    string
	toolName  string
	initInput json.RawMessage
	jsonBuf   strings.Builder
}

func parseAnthropicSSE(ctx context.Context, body io.ReadCloser, defaultModel string, estimatedIn int, pricing Pricing, onEvent func(StreamEvent) error) (StreamResult, error) {
	emit := func(ev StreamEvent) error {
		if onEvent == nil {
			return nil
		}
		return onEvent(ev)
	}

	var usage Usage
	model := defaultModel
	stopReason := ""
	states := make(map[int]*anthropicBlockState)

	err := readSSE(ctx, body, func(ev sseEvent) error {
		evType := ev.Event
		if evType == "" {
			var probe struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal([]byte(ev.Data), &probe)
			evType = probe.Type
		}

		switch evType {
		case "ping", "message_stop":
			return nil

		case "message_start":
			var msg anthropicStreamMsgStart
			if err := json.Unmarshal([]byte(ev.Data), &msg); err != nil {
				return fmt.Errorf("anthropic message_start: %w", err)
			}
			if msg.Message.Model != "" {
				model = msg.Message.Model
			}
			usage.InputTokens = msg.Message.Usage.InputTokens
			usage.CacheWriteTokens = msg.Message.Usage.CacheCreationInputTokens
			usage.CacheReadTokens = msg.Message.Usage.CacheReadInputTokens
			usage.OutputTokens = msg.Message.Usage.OutputTokens
			return nil

		case "content_block_start":
			var bs anthropicBlockStart
			if err := json.Unmarshal([]byte(ev.Data), &bs); err != nil {
				return fmt.Errorf("anthropic content_block_start: %w", err)
			}
			cb := bs.ContentBlock
			st := &anthropicBlockState{
				blockType: cb.Type,
				data:      cb.Data,
				toolID:    cb.ID,
				toolName:  cb.Name,
				initInput: cb.Input,
			}
			if cb.Text != "" {
				st.text.WriteString(cb.Text)
			}
			if cb.Thinking != "" {
				st.thinking.WriteString(cb.Thinking)
			}
			states[bs.Index] = st
			switch cb.Type {
			case session.BlockRedactedThinking:
				return emit(StreamEvent{Type: EventRedactedThinking, Index: bs.Index, Data: cb.Data})
			case session.BlockToolUse:
				return emit(StreamEvent{Type: EventToolUseStart, Index: bs.Index, ToolUseID: cb.ID, ToolName: cb.Name})
			}
			return nil

		case "content_block_delta":
			var bd anthropicBlockDelta
			if err := json.Unmarshal([]byte(ev.Data), &bd); err != nil {
				return fmt.Errorf("anthropic content_block_delta: %w", err)
			}
			st, ok := states[bd.Index]
			if !ok {
				return fmt.Errorf("anthropic delta for unknown block index %d", bd.Index)
			}
			switch bd.Delta.Type {
			case "text_delta":
				st.text.WriteString(bd.Delta.Text)
				return emit(StreamEvent{Type: EventTextDelta, Index: bd.Index, Text: bd.Delta.Text})
			case "thinking_delta":
				st.thinking.WriteString(bd.Delta.Thinking)
				return emit(StreamEvent{Type: EventThinkingDelta, Index: bd.Index, Thinking: bd.Delta.Thinking})
			case "signature_delta":
				st.sig.WriteString(bd.Delta.Signature)
				return nil
			case "input_json_delta":
				st.jsonBuf.WriteString(bd.Delta.PartialJSON)
				return emit(StreamEvent{Type: EventToolUseDelta, Index: bd.Index, ToolUseID: st.toolID, InputDelta: bd.Delta.PartialJSON})
			default:
				return nil
			}

		case "content_block_stop":
			var stop anthropicBlockStop
			if err := json.Unmarshal([]byte(ev.Data), &stop); err != nil {
				return fmt.Errorf("anthropic content_block_stop: %w", err)
			}
			if st, ok := states[stop.Index]; ok && st.blockType == session.BlockToolUse {
				return emit(StreamEvent{Type: EventToolUseStop, Index: stop.Index, ToolUseID: st.toolID, ToolName: st.toolName})
			}
			return nil

		case "message_delta":
			var md anthropicMsgDelta
			if err := json.Unmarshal([]byte(ev.Data), &md); err != nil {
				return fmt.Errorf("anthropic message_delta: %w", err)
			}
			if md.Delta.StopReason != "" {
				stopReason = md.Delta.StopReason
			}
			if md.Usage.InputTokens != nil {
				usage.InputTokens = *md.Usage.InputTokens
			}
			if md.Usage.CacheCreationInputTokens != nil {
				usage.CacheWriteTokens = *md.Usage.CacheCreationInputTokens
			}
			if md.Usage.CacheReadInputTokens != nil {
				usage.CacheReadTokens = *md.Usage.CacheReadInputTokens
			}
			if md.Usage.OutputTokens != nil {
				usage.OutputTokens = *md.Usage.OutputTokens
			}
			return nil

		case "error":
			var ae anthropicSSEError
			if err := json.Unmarshal([]byte(ev.Data), &ae); err == nil && ae.Error.Message != "" {
				return fmt.Errorf("anthropic stream error (%s): %s", ae.Error.Type, ae.Error.Message)
			}
			return fmt.Errorf("anthropic stream error: %s", ev.Data)

		default:
			return nil
		}
	})
	if err != nil {
		return StreamResult{}, err
	}

	indices := make([]int, 0, len(states))
	for idx := range states {
		indices = append(indices, idx)
	}
	sort.Ints(indices)

	blocks := make([]session.ContentBlock, 0, len(indices))
	for _, idx := range indices {
		st := states[idx]
		switch st.blockType {
		case session.BlockText:
			blocks = append(blocks, session.ContentBlock{
				Type: session.BlockText,
				Text: st.text.String(),
			})
		case session.BlockThinking:
			blocks = append(blocks, session.ContentBlock{
				Type:      session.BlockThinking,
				Thinking:  st.thinking.String(),
				Signature: st.sig.String(),
			})
		case session.BlockRedactedThinking:
			blocks = append(blocks, session.ContentBlock{
				Type: session.BlockRedactedThinking,
				Data: st.data,
			})
		case session.BlockToolUse:
			raw := json.RawMessage(strings.TrimSpace(st.jsonBuf.String()))
			if len(raw) == 0 {
				raw = st.initInput
			}
			compacted, err := compactJSONObject(raw)
			if err != nil {
				return StreamResult{}, fmt.Errorf("anthropic tool_use %q invalid JSON input: %w", st.toolName, err)
			}
			blocks = append(blocks, session.ContentBlock{
				Type:  session.BlockToolUse,
				ID:    st.toolID,
				Name:  st.toolName,
				Input: compacted,
			})
		}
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
