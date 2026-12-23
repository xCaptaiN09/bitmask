package provider_test

import (
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

func imageRendered(t *testing.T) session.RenderedRequest {
	t.Helper()
	events := []session.Event{
		{Seq: 1, Type: session.EventSessionStart, SessionStart: &session.SessionStartPayload{
			SessionID: "s1", Mode: session.ModeGuided, Provider: "anthropic", Model: "claude-sonnet-5-5",
			System: []session.TextBlock{{Type: session.BlockText, Text: "sys"}},
			Tools:  []session.ToolDef{},
		}},
		{Seq: 2, Type: session.EventUserMessage, UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{
			{Type: session.BlockText, Text: "what is this?"},
			{Type: session.BlockImage, MediaType: "image/png", ImageData: "aGVsbG8="},
		}}},
	}
	r, err := session.Render(events)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAnthropicImageWire(t *testing.T) {
	body, err := provider.BuildAnthropicBody(provider.StreamRequest{Rendered: imageRendered(t), Model: "claude-sonnet-5-5"}, false, provider.LookupModelCaps("anthropic", "claude-sonnet-5-5"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.Contains(s, `"type":"image","source":{"type":"base64","media_type":"image/png","data":"aGVsbG8="}`) {
		t.Fatalf("anthropic image wire wrong: %s", s)
	}
}

func TestOpenAIImageWire(t *testing.T) {
	caps := provider.LookupModelCaps("openai", "gpt-5.6")
	body, err := provider.BuildOpenAIChatBody(provider.StreamRequest{Rendered: imageRendered(t), Model: "gpt-5.6"}, caps, true, true)
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.Contains(s, `"type":"image_url","image_url":{"url":"data:image/png;base64,aGVsbG8="}`) {
		t.Fatalf("openai image wire wrong: %s", s)
	}
	if !strings.Contains(s, `"type":"text","text":"what is this?"`) {
		t.Fatalf("openai multipart text part missing: %s", s)
	}
}