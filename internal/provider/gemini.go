package provider

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

const (
	defaultGeminiBaseURL      = "https://generativelanguage.googleapis.com/v1beta"
	defaultAntigravityBaseURL = "https://daily-cloudcode-pa.googleapis.com"
)

// GeminiConfig configures the native Gemini / Antigravity SSE client.
type GeminiConfig struct {
	BaseURL    string
	Auth       AuthProvider
	HTTPClient *http.Client
	// Antigravity mode wraps requests in the Code Assist envelope.
	Antigravity bool
	ProjectID   string
	UserAgent   string
}

// GeminiClient streams Gemini-style generateContent SSE. It serves both the
// public API-key endpoint and the Antigravity subscription gateway.
type GeminiClient struct {
	baseURL     string
	auth        AuthProvider
	httpClient  *http.Client
	antigravity bool
	projectID   string
	userAgent   string
}

// NewGeminiClient constructs a native Gemini API-key provider.
func NewGeminiClient(cfg GeminiConfig) *GeminiClient {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		if cfg.Antigravity {
			base = defaultAntigravityBaseURL
		} else {
			base = defaultGeminiBaseURL
		}
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	return &GeminiClient{
		baseURL: base, auth: cfg.Auth, httpClient: client,
		antigravity: cfg.Antigravity, projectID: cfg.ProjectID, userAgent: cfg.UserAgent,
	}
}

// Name returns the provider identifier.
func (c *GeminiClient) Name() string {
	if c.antigravity {
		return "antigravity"
	}
	return "gemini"
}

// Capabilities returns Gemini-family capabilities.
func (c *GeminiClient) Capabilities(model string) ModelCaps {
	p := "gemini"
	if c.antigravity {
		p = "antigravity"
	}
	caps := LookupModelCaps(p, model)
	caps.SupportsEffort = true
	caps.EffortCacheSafe = true
	return caps
}

// --- wire structs ---

type geminiPart struct {
	Text             string              `json:"text,omitempty"`
	Thought          bool                `json:"thought,omitempty"`
	ThoughtSignature string              `json:"thoughtSignature,omitempty"`
	InlineData       *geminiInlineData   `json:"inlineData,omitempty"`
	FunctionCall     *geminiFunctionCall `json:"functionCall,omitempty"`
	FunctionResponse *geminiFuncResponse `json:"functionResponse,omitempty"`
}

type geminiInlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type geminiFunctionCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
	ID   string          `json:"id,omitempty"`
}

type geminiFuncResponse struct {
	Name     string          `json:"name"`
	ID       string          `json:"id,omitempty"`
	Response json.RawMessage `json:"response"`
}

type geminiContent struct {
	Role  string       `json:"role"`
	Parts []geminiPart `json:"parts"`
}

type geminiFunctionDecl struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type geminiTool struct {
	FunctionDeclarations []geminiFunctionDecl `json:"functionDeclarations"`
}

type geminiThinkingConfig struct {
	ThinkingBudget  int  `json:"thinkingBudget,omitempty"`
	IncludeThoughts bool `json:"includeThoughts,omitempty"`
}

type geminiGenerationConfig struct {
	MaxOutputTokens int                   `json:"maxOutputTokens,omitempty"`
	ThinkingConfig  *geminiThinkingConfig `json:"thinkingConfig,omitempty"`
}

type geminiInnerRequest struct {
	Contents          []geminiContent         `json:"contents"`
	SystemInstruction *geminiContent          `json:"systemInstruction,omitempty"`
	Tools             []geminiTool            `json:"tools,omitempty"`
	GenerationConfig  *geminiGenerationConfig `json:"generationConfig,omitempty"`
}

type geminiEnvelope struct {
	Project     string             `json:"project"`
	Model       string             `json:"model"`
	Request     geminiInnerRequest `json:"request"`
	UserAgent   string             `json:"userAgent"`
	RequestType string             `json:"requestType"`
	RequestID   string             `json:"requestId"`
}

func geminiThinkingBudget(effort string) int {
	switch effort {
	case "minimal":
		return 1024
	case "low":
		return 2048
	case "medium":
		return 8192
	case "high":
		return 16384
	case "max", "xhigh":
		return 24576
	default:
		return 0
	}
}

// buildGeminiInner converts the canonical rendered request into Gemini contents.
func buildGeminiInner(req StreamRequest, caps ModelCaps) (geminiInnerRequest, error) {
	inner := geminiInnerRequest{Contents: []geminiContent{}}

	var sysParts []geminiPart
	for _, sys := range req.Rendered.Canonical.System {
		sysParts = append(sysParts, geminiPart{Text: sys.Text})
	}
	if len(sysParts) > 0 {
		inner.SystemInstruction = &geminiContent{Role: "user", Parts: sysParts}
	}

	if len(req.Rendered.Canonical.Tools) > 0 {
		decls := make([]geminiFunctionDecl, 0, len(req.Rendered.Canonical.Tools))
		for _, t := range req.Rendered.Canonical.Tools {
			schema, err := compactJSONObject(t.InputSchema)
			if err != nil {
				return inner, fmt.Errorf("gemini tool %q schema: %w", t.Name, err)
			}
			decls = append(decls, geminiFunctionDecl{Name: t.Name, Description: t.Description, Parameters: schema})
		}
		inner.Tools = []geminiTool{{FunctionDeclarations: decls}}
	}

	// tool_use id -> name for functionResponse mapping.
	toolNames := map[string]string{}
	for _, m := range req.Rendered.Canonical.Messages {
		for _, b := range m.Content {
			if b.Type == session.BlockToolUse {
				toolNames[b.ID] = b.Name
			}
		}
	}

	for _, m := range req.Rendered.Canonical.Messages {
		content := geminiContent{Role: "user", Parts: []geminiPart{}}
		if m.Role == session.RoleAssistant {
			content.Role = "model"
		}
		for _, b := range m.Content {
			switch b.Type {
			case session.BlockText:
				content.Parts = append(content.Parts, geminiPart{Text: b.Text})
			case session.BlockImage:
				if m.Role == session.RoleUser {
					content.Parts = append(content.Parts, geminiPart{InlineData: &geminiInlineData{MimeType: b.MediaType, Data: b.ImageData}})
				}
			case session.BlockDocument:
				if m.Role == session.RoleUser {
					content.Parts = append(content.Parts, geminiPart{InlineData: &geminiInlineData{MimeType: b.MediaType, Data: b.ImageData}})
				}
			case session.BlockThinking:
				p := geminiPart{Text: b.Thinking, Thought: true}
				if b.Signature != "" {
					p.ThoughtSignature = b.Signature
				}
				content.Parts = append(content.Parts, p)
			case session.BlockToolUse:
				args := json.RawMessage(`{}`)
				if len(bytes.TrimSpace(b.Input)) > 0 {
					args = b.Input
				}
				fc := &geminiFunctionCall{Name: b.Name, Args: args, ID: b.ID}
				p := geminiPart{FunctionCall: fc}
				if b.Signature != "" {
					p.ThoughtSignature = b.Signature
				}
				content.Parts = append(content.Parts, p)
			case session.BlockToolResult:
				name := toolNames[b.ToolUseID]
				if name == "" {
					name = "tool"
				}
				resp, _ := marshalCanonicalJSON(struct {
					Output string `json:"output"`
				}{Output: b.Content})
				content.Parts = append(content.Parts, geminiPart{FunctionResponse: &geminiFuncResponse{
					Name: name, ID: b.ToolUseID, Response: resp,
				}})
			}
		}
		if len(content.Parts) > 0 {
			inner.Contents = append(inner.Contents, content)
		}
	}

	maxOut := resolveMaxTokens(req, caps)
	gen := &geminiGenerationConfig{MaxOutputTokens: maxOut}
	if caps.SupportsEffort {
		if budget := geminiThinkingBudget(req.Effort); budget > 0 {
			if gen.MaxOutputTokens <= budget {
				gen.MaxOutputTokens = budget + 4096
			}
			gen.ThinkingConfig = &geminiThinkingConfig{ThinkingBudget: budget, IncludeThoughts: true}
		}
	}
	inner.GenerationConfig = gen
	return inner, nil
}

// --- SSE response structs ---

type geminiSSEChunk struct {
	Response geminiStreamResponse `json:"response"` // antigravity envelope
	geminiStreamResponse
}

type geminiStreamResponse struct {
	Candidates []struct {
		Content struct {
			Role  string       `json:"role"`
			Parts []geminiPart `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount        int `json:"promptTokenCount"`
		CandidatesTokenCount    int `json:"candidatesTokenCount"`
		ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
		CachedContentTokenCount int `json:"cachedContentTokenCount"`
	} `json:"usageMetadata"`
	ModelVersion string `json:"modelVersion"`
}

func (g *geminiSSEChunk) effective() geminiStreamResponse {
	if len(g.Response.Candidates) > 0 || g.Response.UsageMetadata.PromptTokenCount > 0 {
		return g.Response
	}
	return g.geminiStreamResponse
}

func randomRequestID() string {
	buf := make([]byte, 12)
	_, _ = rand.Read(buf)
	return "agent-" + hex.EncodeToString(buf)
}

// Stream sends one streamGenerateContent request and normalizes events.
func (c *GeminiClient) Stream(ctx context.Context, req StreamRequest, onEvent func(StreamEvent) error) (StreamResult, error) {
	model := resolveModel(req)
	if strings.TrimSpace(model) == "" {
		return StreamResult{}, errors.New("gemini request missing model")
	}
	caps := c.Capabilities(model)
	inner, err := buildGeminiInner(req, caps)
	if err != nil {
		return StreamResult{}, err
	}

	var body []byte
	var url string
	if c.antigravity {
		project := c.projectID
		if project == "" {
			return StreamResult{}, errors.New("antigravity project id missing; run: bitmask login antigravity")
		}
		body, err = marshalCanonicalJSON(geminiEnvelope{
			Project: project, Model: model, Request: inner,
			UserAgent: "antigravity", RequestType: "agent", RequestID: randomRequestID(),
		})
		url = c.baseURL + "/v1internal:streamGenerateContent?alt=sse"
	} else {
		body, err = marshalCanonicalJSON(inner)
		url = c.baseURL + "/models/" + model + ":streamGenerateContent?alt=sse"
	}
	if err != nil {
		return StreamResult{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return StreamResult{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if c.userAgent != "" {
		httpReq.Header.Set("User-Agent", c.userAgent)
	}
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
		return StreamResult{}, fmt.Errorf("%s HTTP %d: %s", c.Name(), resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var blocks []session.ContentBlock
	var textBuf strings.Builder
	var thinkingBuf strings.Builder
	var lastSignature string
	var usage Usage
	stopReason := ""
	modelVersion := model
	toolSeq := 0

	flushText := func() {
		if textBuf.Len() > 0 {
			blocks = append(blocks, session.ContentBlock{Type: session.BlockText, Text: textBuf.String()})
			textBuf.Reset()
		}
	}
	flushThinking := func() {
		if thinkingBuf.Len() > 0 {
			blocks = append(blocks, session.ContentBlock{Type: session.BlockThinking, Thinking: thinkingBuf.String(), Signature: lastSignature})
			thinkingBuf.Reset()
			lastSignature = ""
		}
	}

	err = readSSE(ctx, resp.Body, func(ev sseEvent) error {
		var chunk geminiSSEChunk
		if err := json.Unmarshal([]byte(ev.Data), &chunk); err != nil {
			return nil
		}
		r := chunk.effective()
		if r.ModelVersion != "" {
			modelVersion = r.ModelVersion
		}
		if u := r.UsageMetadata; u.PromptTokenCount > 0 {
			cached := u.CachedContentTokenCount
			usage.InputTokens = max(0, u.PromptTokenCount-cached)
			usage.OutputTokens = u.CandidatesTokenCount + u.ThoughtsTokenCount
			usage.CacheReadTokens = cached
		}
		for _, cand := range r.Candidates {
			if cand.FinishReason != "" {
				stopReason = cand.FinishReason
			}
			for _, part := range cand.Content.Parts {
				switch {
				case part.FunctionCall != nil:
					flushThinking()
					flushText()
					toolSeq++
					id := part.FunctionCall.ID
					if id == "" {
						id = fmt.Sprintf("call_%d_%s", toolSeq, part.FunctionCall.Name)
					}
					args := part.FunctionCall.Args
					if len(bytes.TrimSpace(args)) == 0 {
						args = json.RawMessage(`{}`)
					}
					blocks = append(blocks, session.ContentBlock{
						Type: session.BlockToolUse, ID: id, Name: part.FunctionCall.Name,
						Input: args, Signature: part.ThoughtSignature,
					})
					if err := onEvent(StreamEvent{Type: EventToolUseStart, ToolUseID: id, ToolName: part.FunctionCall.Name}); err != nil {
						return err
					}
					if err := onEvent(StreamEvent{Type: EventToolUseStop, ToolUseID: id}); err != nil {
						return err
					}
				case part.Thought && part.Text != "":
					flushText()
					thinkingBuf.WriteString(part.Text)
					if part.ThoughtSignature != "" {
						lastSignature = part.ThoughtSignature
					}
					if err := onEvent(StreamEvent{Type: EventThinkingDelta, Thinking: part.Text}); err != nil {
						return err
					}
				case part.Text != "":
					flushThinking()
					textBuf.WriteString(part.Text)
					if part.ThoughtSignature != "" {
						// Signature attached to the next functionCall or thinking flush.
						lastSignature = part.ThoughtSignature
					}
					if err := onEvent(StreamEvent{Type: EventTextDelta, Text: part.Text}); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return StreamResult{}, err
	}
	flushThinking()
	flushText()

	usage = ReconcileUsage(usage, req.EstimatedInputTokens, caps.Pricing)
	return StreamResult{Blocks: blocks, Usage: usage, StopReason: stopReason, Model: modelVersion}, nil
}
