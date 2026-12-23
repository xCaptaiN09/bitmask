package provider_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

func toolRendered(t *testing.T) session.RenderedRequest {
	t.Helper()
	events := []session.Event{
		{Seq: 1, Type: session.EventSessionStart, SessionStart: &session.SessionStartPayload{
			SessionID: "s1", Mode: session.ModeGuided, Provider: "codex", Model: "gpt-5.4",
			System: []session.TextBlock{{Type: session.BlockText, Text: "sys"}},
			Tools: []session.ToolDef{{Name: "bash", Description: "run", InputSchema: []byte(`{"type":"object"}`)}},
		}},
		{Seq: 2, Type: session.EventUserMessage, UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{
			{Type: session.BlockText, Text: "list files"},
		}}},
		{Seq: 3, Type: session.EventAssistantMessage, AssistantMessage: &session.MessagePayload{Blocks: []session.ContentBlock{
			{Type: session.BlockThinking, Thinking: "plan", Signature: "ENC_BLOB"},
			{Type: session.BlockToolUse, ID: "call_1", Name: "bash", Input: []byte(`{"command":"ls"}`)},
		}}},
		{Seq: 4, Type: session.EventToolResult, ToolResult: &session.ToolResultPayload{ToolUseID: "call_1", ToolName: "bash", Content: "a.go"}},
	}
	r, err := session.Render(events)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCodexBodyShape(t *testing.T) {
	body, err := provider.BuildCodexBody(provider.StreamRequest{
		Rendered: toolRendered(t), Model: "gpt-5.4", Effort: "medium",
	}, provider.LookupModelCaps("openai", "gpt-5.4"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, want := range []string{
		`"instructions":"sys"`,
		`"type":"function_call","call_id":"call_1","name":"bash","arguments":"{\"command\":\"ls\"}"`,
		`"type":"function_call_output","call_id":"call_1","output":"a.go"`,
		`"type":"reasoning","encrypted_content":"ENC_BLOB"`,
		`"store":false`, `"stream":true`,
		`"include":["reasoning.encrypted_content"]`,
		`"reasoning":{"effort":"medium"}`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("codex body missing %s\nbody: %s", want, s)
		}
	}
	// Prefix field order: model, instructions, input, tools before tail.
	if strings.Index(s, `"input"`) > strings.Index(s, `"tools"`) {
		t.Fatal("input must precede tools")
	}
}

func TestCodexStreamSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("OpenAI-Beta") != "responses=experimental" {
			t.Errorf("missing beta header")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"function_call\",\"call_id\":\"c1\",\"name\":\"bash\"}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.function_call_arguments.delta\",\"item_id\":\"c1\",\"delta\":\"{\\\"command\\\":\\\"ls\\\"}\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"c1\",\"name\":\"bash\",\"arguments\":\"{\\\"command\\\":\\\"ls\\\"}\"}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"done\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"done\"}]}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":100,\"output_tokens\":20,\"input_tokens_details\":{\"cached_tokens\":80}}}}\n\n")
	}))
	defer srv.Close()

	c := provider.NewCodexClient(provider.CodexConfig{BaseURL: srv.URL, Auth: provider.NoAuth{}})
	res, err := c.Stream(context.Background(), provider.StreamRequest{Rendered: toolRendered(t), Model: "gpt-5.4"}, func(provider.StreamEvent) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Blocks) != 2 {
		t.Fatalf("expected tool_use + text blocks, got %d: %+v", len(res.Blocks), res.Blocks)
	}
	if res.Blocks[0].Type != session.BlockToolUse || res.Blocks[0].ID != "c1" {
		t.Fatalf("bad tool block: %+v", res.Blocks[0])
	}
	if res.Usage.InputTokens != 20 || res.Usage.CacheReadTokens != 80 || res.Usage.OutputTokens != 20 {
		t.Fatalf("usage normalization wrong: %+v", res.Usage)
	}
}

func TestGeminiStreamSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, ":streamGenerateContent") || r.URL.Query().Get("alt") != "sse" {
			t.Errorf("unexpected URL %s", r.URL.String())
		}
		if r.Header.Get("x-goog-api-key") != "test-key" {
			t.Errorf("missing api key header")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"thinking...\",\"thought\":true,\"thoughtSignature\":\"SIG\"}]}}]}\n\n")
		fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"functionCall\":{\"name\":\"bash\",\"args\":{\"command\":\"ls\"},\"id\":\"fc1\"},\"thoughtSignature\":\"SIG2\"}]}}]}\n\n")
		fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":50,\"candidatesTokenCount\":10,\"cachedContentTokenCount\":30},\"modelVersion\":\"gemini-2.5-flash\"}\n\n")
	}))
	defer srv.Close()

	c := provider.NewGeminiClient(provider.GeminiConfig{
		BaseURL: srv.URL,
		Auth:    provider.StaticHeaderAuth{Header: "x-goog-api-key", Value: "test-key"},
	})
	res, err := c.Stream(context.Background(), provider.StreamRequest{Rendered: toolRendered(t), Model: "gemini-2.5-flash", Effort: "medium"}, func(provider.StreamEvent) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	var think, tool, text int
	for _, b := range res.Blocks {
		switch b.Type {
		case session.BlockThinking:
			think++
			if b.Signature != "SIG" {
				t.Fatalf("thought signature lost: %+v", b)
			}
		case session.BlockToolUse:
			tool++
			if b.ID != "fc1" || b.Signature != "SIG2" {
				t.Fatalf("functionCall signature/id lost: %+v", b)
			}
		case session.BlockText:
			text++
		}
	}
	if think != 1 || tool != 1 || text != 1 {
		t.Fatalf("block mix wrong: think=%d tool=%d text=%d", think, tool, text)
	}
	if res.Usage.InputTokens != 20 || res.Usage.CacheReadTokens != 30 {
		t.Fatalf("gemini usage wrong: %+v", res.Usage)
	}
	if res.StopReason != "STOP" {
		t.Fatalf("stop reason: %s", res.StopReason)
	}
}

func TestAntigravityEnvelope(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1internal:streamGenerateContent" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		buf := make([]byte, 64*1024)
		n, _ := r.Body.Read(buf)
		gotBody = string(buf[:n])
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"hi\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":5,\"candidatesTokenCount\":1}}}\n\n")
	}))
	defer srv.Close()

	c := provider.NewGeminiClient(provider.GeminiConfig{
		BaseURL: srv.URL, Antigravity: true, ProjectID: "proj-1",
		Auth: provider.NoAuth{}, UserAgent: "antigravity/hub/2.24.0",
	})
	res, err := c.Stream(context.Background(), provider.StreamRequest{Rendered: toolRendered(t), Model: "gemini-3-flash"}, func(provider.StreamEvent) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotBody, `"project":"proj-1"`) || !strings.Contains(gotBody, `"requestType":"agent"`) {
		t.Fatalf("envelope wrong: %s", gotBody)
	}
	if !strings.Contains(gotBody, `"systemInstruction":{"role":"user","parts":[{"text":"sys"}]}`) {
		t.Fatalf("systemInstruction shape wrong: %s", gotBody)
	}
	if len(res.Blocks) != 1 || res.Blocks[0].Text != "hi" {
		t.Fatalf("bad blocks: %+v", res.Blocks)
	}
	if c.Name() != "antigravity" {
		t.Fatalf("name: %s", c.Name())
	}
}