package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

const defaultCodexBaseURL = "https://chatgpt.com/backend-api/codex"

// codexClientVersion is the client version advertised to the subscription
// backend. The catalog and responses endpoint gate slugs on
// minimal_client_version, so a forward-compatible version exposes every model
// the account is entitled to — new plan models appear live, no release needed.
const codexClientVersion = "99.99.99"

// CodexConfig configures the ChatGPT subscription Responses API client.
type CodexConfig struct {
	BaseURL    string
	Auth       AuthProvider
	HTTPClient *http.Client
	Originator string
}

// CodexClient streams chatgpt.com/backend-api/codex/responses using subscription OAuth.
type CodexClient struct {
	baseURL    string
	auth       AuthProvider
	httpClient *http.Client
	originator string
}

// NewCodexClient constructs a ChatGPT/Codex subscription provider.
func NewCodexClient(cfg CodexConfig) *CodexClient {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = defaultCodexBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	orig := cfg.Originator
	if orig == "" {
		orig = "codex_cli_rs"
	}
	return &CodexClient{baseURL: base, auth: cfg.Auth, httpClient: client, originator: orig}
}

// Name returns the provider identifier.
func (c *CodexClient) Name() string { return "codex" }

// Capabilities returns OpenAI-family capabilities for the subscription path.
func (c *CodexClient) Capabilities(model string) ModelCaps {
	caps := LookupModelCaps("openai", model)
	caps.Provider = "codex"
	caps.SupportsPromptCacheKey = true
	caps.SupportsStreamOptions = false
	// Subscription billing: token accounting still tracked, USD cost is zero.
	caps.Pricing = Pricing{}
	return caps
}

// --- wire structs (explicit, deterministic key order) ---

type codexTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      bool            `json:"strict"`
}

type codexReasoning struct {
	Effort string `json:"effort,omitempty"`
}

type codexRequest struct {
	Model             string          `json:"model"`
	Instructions      string          `json:"instructions"`
	Input             []codexItem     `json:"input"`
	Tools             []codexTool     `json:"tools"`
	ToolChoice        string          `json:"tool_choice"`
	ParallelToolCalls bool            `json:"parallel_tool_calls"`
	Reasoning         *codexReasoning `json:"reasoning,omitempty"`
	Store             bool            `json:"store"`
	Stream            bool            `json:"stream"`
	Include           []string        `json:"include,omitempty"`
	PromptCacheKey    string          `json:"prompt_cache_key,omitempty"`
}

// codexItem is one Responses input item. Exactly the fields for its Type are set.
type codexItem struct {
	Type             string         `json:"type,omitempty"`
	Role             string         `json:"role,omitempty"`
	Content          []codexContent `json:"content,omitempty"`
	CallID           string         `json:"call_id,omitempty"`
	Name             string         `json:"name,omitempty"`
	Arguments        string         `json:"arguments,omitempty"`
	Output           string         `json:"output,omitempty"`
	EncryptedContent string         `json:"encrypted_content,omitempty"`
	Summary          []codexSummary `json:"summary,omitempty"`
}

type codexContent struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	Filename string `json:"filename,omitempty"`
	FileData string `json:"file_data,omitempty"`
}

type codexSummary struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// BuildCodexBody encodes the deterministic Responses request payload.
func BuildCodexBody(req StreamRequest, caps ModelCaps) ([]byte, error) {
	model := resolveModel(req)
	if strings.TrimSpace(model) == "" {
		return nil, errors.New("codex request missing model")
	}

	var instructions []string
	for _, sys := range req.Rendered.Canonical.System {
		instructions = append(instructions, sys.Text)
	}

	tools := make([]codexTool, 0, len(req.Rendered.Canonical.Tools))
	for _, t := range req.Rendered.Canonical.Tools {
		schema, err := compactJSONObject(t.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("codex tool %q schema: %w", t.Name, err)
		}
		tools = append(tools, codexTool{
			Type: "function", Name: t.Name, Description: t.Description,
			Parameters: schema, Strict: false,
		})
	}

	input := make([]codexItem, 0, len(req.Rendered.Canonical.Messages))
	for _, m := range req.Rendered.Canonical.Messages {
		switch m.Role {
		case session.RoleUser:
			var parts []codexContent
			for _, b := range m.Content {
				switch b.Type {
				case session.BlockText:
					parts = append(parts, codexContent{Type: "input_text", Text: b.Text})
				case session.BlockImage:
					parts = append(parts, codexContent{Type: "input_image", ImageURL: "data:" + b.MediaType + ";base64," + b.ImageData})
				case session.BlockDocument:
					parts = append(parts, codexContent{Type: "input_file", Filename: b.Name, FileData: "data:" + b.MediaType + ";base64," + b.ImageData})
				case session.BlockToolResult:
					input = append(input, codexItem{Type: "function_call_output", CallID: b.ToolUseID, Output: b.Content})
				}
			}
			if len(parts) > 0 {
				input = append(input, codexItem{Type: "message", Role: "user", Content: parts})
			}
		case session.RoleAssistant:
			var parts []codexContent
			for _, b := range m.Content {
				switch b.Type {
				case session.BlockText:
					parts = append(parts, codexContent{Type: "output_text", Text: b.Text})
				case session.BlockThinking:
					if b.Signature != "" {
						item := codexItem{Type: "reasoning", EncryptedContent: b.Signature}
						if b.Thinking != "" {
							item.Summary = []codexSummary{{Type: "summary_text", Text: b.Thinking}}
						}
						input = append(input, item)
					}
				case session.BlockRedactedThinking:
					// Encrypted reasoning payload stored verbatim in Data.
					var enc struct {
						EncryptedContent string `json:"encrypted_content"`
					}
					if json.Unmarshal(b.Data, &enc) == nil && enc.EncryptedContent != "" {
						input = append(input, codexItem{Type: "reasoning", EncryptedContent: enc.EncryptedContent})
					}
				case session.BlockToolUse:
					args := "{}"
					if len(bytes.TrimSpace(b.Input)) > 0 {
						args = string(b.Input)
					}
					input = append(input, codexItem{Type: "function_call", CallID: b.ID, Name: b.Name, Arguments: args})
				}
			}
			if len(parts) > 0 {
				input = append(input, codexItem{Type: "message", Role: "assistant", Content: parts})
			}
		}
	}

	body := codexRequest{
		Model:             model,
		Instructions:      strings.Join(instructions, "\n\n"),
		Input:             input,
		Tools:             tools,
		ToolChoice:        "auto",
		ParallelToolCalls: false,
		Store:             false,
		Stream:            true,
		Include:           []string{"reasoning.encrypted_content"},
		PromptCacheKey:    resolvePromptCacheKey(req),
	}
	if caps.SupportsEffort && req.Effort != "" {
		body.Reasoning = &codexReasoning{Effort: req.Effort}
	}
	return marshalCanonicalJSON(body)
}

// --- SSE event structs ---

type codexSSEEvent struct {
	Type     string          `json:"type"`
	Delta    string          `json:"delta"`
	ItemID   string          `json:"item_id"`
	Item     json.RawMessage `json:"item"`
	Response json.RawMessage `json:"response"`
}

type codexDoneItem struct {
	Type             string         `json:"type"`
	ID               string         `json:"id"`
	CallID           string         `json:"call_id"`
	Name             string         `json:"name"`
	Arguments        string         `json:"arguments"`
	EncryptedContent string         `json:"encrypted_content"`
	Content          []codexContent `json:"content"`
	Summary          []codexSummary `json:"summary"`
}

type codexCompletedResponse struct {
	Status string `json:"status"`
	Usage  struct {
		InputTokens        int `json:"input_tokens"`
		OutputTokens       int `json:"output_tokens"`
		InputTokensDetails struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"input_tokens_details"`
	} `json:"usage"`
}

// Stream sends one Responses request and normalizes the SSE event stream.
func (c *CodexClient) Stream(ctx context.Context, req StreamRequest, onEvent func(StreamEvent) error) (StreamResult, error) {
	caps := c.Capabilities(resolveModel(req))
	body, err := BuildCodexBody(req, caps)
	if err != nil {
		return StreamResult{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/responses", bytes.NewReader(body))
	if err != nil {
		return StreamResult{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("OpenAI-Beta", "responses=experimental")
	httpReq.Header.Set("originator", c.originator)
	httpReq.Header.Set("version", codexClientVersion)
	if c.auth != nil {
		if err := c.auth.Apply(ctx, httpReq); err != nil {
			return StreamResult{}, err
		}
	}
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return StreamResult{}, err
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		_ = resp.Body.Close()
		return StreamResult{}, fmt.Errorf("codex HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var blocks []session.ContentBlock
	var usage Usage
	stopReason := ""
	model := resolveModel(req)
	toolArgs := map[string]*strings.Builder{}
	toolMeta := map[string]codexDoneItem{}
	toolOrder := []string{}

	err = readSSE(ctx, resp.Body, func(ev sseEvent) error {
		var ce codexSSEEvent
		if err := json.Unmarshal([]byte(ev.Data), &ce); err != nil {
			return nil // ignore malformed keepalives
		}
		switch ce.Type {
		case "response.output_text.delta":
			if ce.Delta != "" {
				return onEvent(StreamEvent{Type: EventTextDelta, Text: ce.Delta})
			}
		case "response.output_item.added":
			var it codexDoneItem
			if json.Unmarshal(ce.Item, &it) == nil && it.Type == "function_call" {
				id := it.CallID
				if id == "" {
					id = it.ID
				}
				toolMeta[id] = it
				toolOrder = append(toolOrder, id)
				toolArgs[id] = &strings.Builder{}
				return onEvent(StreamEvent{Type: EventToolUseStart, ToolUseID: id, ToolName: it.Name})
			}
		case "response.function_call_arguments.delta":
			if b := toolArgs[ce.ItemID]; b != nil {
				b.WriteString(ce.Delta)
				return onEvent(StreamEvent{Type: EventToolUseDelta, ToolUseID: ce.ItemID, InputDelta: ce.Delta})
			}
		case "response.output_item.done":
			var it codexDoneItem
			if json.Unmarshal(ce.Item, &it) != nil {
				return nil
			}
			switch it.Type {
			case "function_call":
				id := it.CallID
				if id == "" {
					id = it.ID
				}
				args := it.Arguments
				if b := toolArgs[id]; b != nil && b.Len() > 0 {
					args = b.String()
				}
				blocks = append(blocks, session.ContentBlock{
					Type: session.BlockToolUse, ID: id, Name: it.Name,
					Input: json.RawMessage(defaultEmptyObject(args)),
				})
				return onEvent(StreamEvent{Type: EventToolUseStop, ToolUseID: id})
			case "reasoning":
				if it.EncryptedContent != "" {
					var summary []string
					for _, s := range it.Summary {
						summary = append(summary, s.Text)
					}
					blocks = append(blocks, session.ContentBlock{
						Type: session.BlockThinking, Thinking: strings.Join(summary, "\n"), Signature: it.EncryptedContent,
					})
				}
			case "message":
				for _, part := range it.Content {
					if part.Type == "output_text" && part.Text != "" {
						blocks = append(blocks, session.ContentBlock{Type: session.BlockText, Text: part.Text})
					}
				}
			}
		case "response.completed", "response.done":
			var cr codexCompletedResponse
			if json.Unmarshal(ce.Response, &cr) == nil {
				cached := cr.Usage.InputTokensDetails.CachedTokens
				usage.InputTokens = max(0, cr.Usage.InputTokens-cached)
				usage.OutputTokens = cr.Usage.OutputTokens
				usage.CacheReadTokens = cached
				stopReason = cr.Status
			}
		case "response.failed", "response.incomplete":
			var cr codexCompletedResponse
			_ = json.Unmarshal(ce.Response, &cr)
			stopReason = cr.Status
			if stopReason == "" {
				stopReason = ce.Type
			}
		}
		return nil
	})
	if err != nil {
		return StreamResult{}, err
	}

	usage = ReconcileUsage(usage, req.EstimatedInputTokens, caps.Pricing)
	return StreamResult{Blocks: blocks, Usage: usage, StopReason: stopReason, Model: model}, nil
}

func defaultEmptyObject(s string) string {
	if strings.TrimSpace(s) == "" {
		return "{}"
	}
	return s
}
