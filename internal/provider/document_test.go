package provider_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

func docRendered(t *testing.T) session.RenderedRequest {
	t.Helper()
	events := []session.Event{
		{Seq: 1, Type: session.EventSessionStart, SessionStart: &session.SessionStartPayload{
			SessionID: "s1", Mode: session.ModeGuided, Provider: "anthropic", Model: "claude-sonnet-5-5",
			System: []session.TextBlock{{Type: session.BlockText, Text: "sys"}},
			Tools:  []session.ToolDef{},
		}},
		{Seq: 2, Type: session.EventUserMessage, UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{
			{Type: session.BlockText, Text: "summarize"},
			{Type: session.BlockDocument, MediaType: "application/pdf", ImageData: "aGVsbG8=", Name: "spec.pdf"},
		}}},
	}
	r, err := session.Render(events)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAnthropicDocumentWire(t *testing.T) {
	body, err := provider.BuildAnthropicBody(provider.StreamRequest{Rendered: docRendered(t), Model: "claude-sonnet-5-5"}, false, provider.LookupModelCaps("anthropic", "claude-sonnet-5-5"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.Contains(s, `"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"aGVsbG8="},"title":"spec.pdf"`) {
		t.Fatalf("anthropic document wire wrong: %s", s)
	}
}

func TestOpenAIDocumentWire(t *testing.T) {
	body, err := provider.BuildOpenAIChatBody(provider.StreamRequest{Rendered: docRendered(t), Model: "gpt-5.6"}, provider.LookupModelCaps("openai", "gpt-5.6"), true, true)
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.Contains(s, `"type":"file","file":{"filename":"spec.pdf","file_data":"data:application/pdf;base64,aGVsbG8="}`) {
		t.Fatalf("openai document wire wrong: %s", s)
	}
}

func TestCodexDocumentWire(t *testing.T) {
	body, err := provider.BuildCodexBody(provider.StreamRequest{Rendered: docRendered(t), Model: "gpt-6-astra"}, provider.LookupModelCaps("openai", "gpt-6-astra"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.Contains(s, `"type":"input_file","filename":"spec.pdf","file_data":"data:application/pdf;base64,aGVsbG8="`) {
		t.Fatalf("codex document wire wrong: %s", s)
	}
}

func TestGeminiDocumentWire(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = string(raw)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}]}\n\n")
	}))
	defer srv.Close()
	c := provider.NewGeminiClient(provider.GeminiConfig{
		BaseURL: srv.URL,
		Auth:    provider.StaticHeaderAuth{Header: "x-goog-api-key", Value: "test-key"},
	})
	_, err := c.Stream(context.Background(), provider.StreamRequest{Rendered: docRendered(t), Model: "gemini-3-flash"}, func(provider.StreamEvent) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"inlineData":{"mimeType":"application/pdf","data":"aGVsbG8="}`) {
		t.Fatalf("gemini document wire wrong: %s", got)
	}
}
