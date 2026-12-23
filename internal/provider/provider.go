package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

// Provider streams completions from an LLM endpoint using a rendered session log.
type Provider interface {
	Name() string
	Capabilities(model string) ModelCaps
	Stream(ctx context.Context, req StreamRequest, onEvent func(StreamEvent) error) (StreamResult, error)
}

// StreamRequest is the provider-neutral input derived from session.Render.
type StreamRequest struct {
	Rendered             session.RenderedRequest
	Model                string
	MaxTokens            int
	Effort               string
	PromptCacheKey       string
	EstimatedInputTokens int
}

// StreamEventType classifies incremental events delivered during SSE streaming.
type StreamEventType string

const (
	EventTextDelta        StreamEventType = "text_delta"
	EventThinkingDelta    StreamEventType = "thinking_delta"
	EventRedactedThinking StreamEventType = "redacted_thinking"
	EventToolUseStart     StreamEventType = "tool_use_start"
	EventToolUseDelta     StreamEventType = "tool_use_delta"
	EventToolUseStop      StreamEventType = "tool_use_stop"
	EventUsage            StreamEventType = "usage"
	EventDone             StreamEventType = "done"
)

// StreamEvent is one typed streaming update emitted by Provider.Stream.
type StreamEvent struct {
	Type       StreamEventType
	Index      int
	Text       string
	Thinking   string
	Signature  string
	Data       json.RawMessage
	ToolUseID  string
	ToolName   string
	InputDelta string
	Usage      *Usage
	StopReason string
}

// Usage holds normalized per-turn token counts matching internal/session/usage.go.
// InputTokens is strictly uncached input tokens across all providers.
type Usage struct {
	InputTokens          int
	OutputTokens         int
	CacheReadTokens      int
	CacheWriteTokens     int
	EstimatedInputTokens int
	CostUSD              float64
	CacheStatus          string
	ReconcileRatio       float64
}

// StreamResult contains the finalized assistant turn blocks and reconciled usage.
type StreamResult struct {
	Blocks     []session.ContentBlock
	Usage      Usage
	StopReason string
	Model      string
}

func resolveModel(req StreamRequest) string {
	if strings.TrimSpace(req.Model) != "" {
		return req.Model
	}
	return req.Rendered.Model
}

func resolveMaxTokens(req StreamRequest, caps ModelCaps) int {
	if req.MaxTokens > 0 {
		return req.MaxTokens
	}
	if req.Rendered.MaxTokens > 0 {
		return req.Rendered.MaxTokens
	}
	if caps.DefaultMaxTokens > 0 {
		return caps.DefaultMaxTokens
	}
	return 4096
}

func resolvePromptCacheKey(req StreamRequest) string {
	if strings.TrimSpace(req.PromptCacheKey) != "" {
		return req.PromptCacheKey
	}
	h := req.Rendered.HeaderSHA256
	if len(h) > 32 {
		h = h[:32]
	}
	if h == "" {
		return ""
	}
	return "bm-" + h
}

func marshalCanonicalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if len(out) > 0 && out[len(out)-1] == '\n' {
		out = out[:len(out)-1]
	}
	return out, nil
}

func compactJSONObject(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return json.RawMessage(`{}`), nil
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, trimmed); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if len(out) == 0 || out[0] != '{' {
		return nil, errors.New("expected JSON object")
	}
	return json.RawMessage(out), nil
}

func endpointURL(base, versionedPath string) string {
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	p := "/" + strings.TrimLeft(versionedPath, "/")
	if strings.HasPrefix(p, "/v1/") && (strings.HasSuffix(b, "/v1") || strings.HasSuffix(b, "/v1beta/openai") || strings.HasSuffix(b, "/openai") || strings.HasSuffix(b, "/openapi")) {
		return b + strings.TrimPrefix(p, "/v1")
	}
	return b + p
}
