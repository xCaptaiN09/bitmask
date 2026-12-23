package provider_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

func loadPrefixFixture(t *testing.T) []session.Event {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "prefix", "sample_session.ndjson")
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer func() { _ = f.Close() }()
	events, err := session.ReadEvents(f)
	if err != nil {
		t.Fatalf("ReadEvents: %v", err)
	}
	return events
}

func wirePrefixBeforeModel(t *testing.T, body []byte) []byte {
	t.Helper()
	idx := bytes.Index(body, []byte(`],"model":`))
	if idx < 0 {
		t.Fatalf("wire body missing ],\"model\": marker: %s", body)
	}
	return body[:idx]
}

func TestWirePrefixInvariantAnthropicAndOpenAI(t *testing.T) {
	events := loadPrefixFixture(t)

	// 1. Anthropic top-level auto-cache (no stripping inside messages).
	anthCaps := provider.LookupModelCaps("anthropic", "claude-sonnet-5-5")
	var prevAnthAuto []byte
	for n := 1; n <= len(events); n++ {
		req, err := session.Render(events[:n])
		if err != nil {
			t.Fatalf("Render[:%d]: %v", n, err)
		}
		if len(req.PendingToolIDs) != 0 {
			continue
		}
		body, err := provider.BuildAnthropicBody(provider.StreamRequest{Rendered: req, Effort: "medium"}, false, anthCaps)
		if err != nil {
			t.Fatalf("BuildAnthropicBody auto[:%d]: %v", n, err)
		}
		if !bytes.Contains(body, []byte(`"cache_control":{"type":"ephemeral"}`)) {
			t.Fatalf("expected root cache_control in auto mode: %s", body)
		}
		prefix := wirePrefixBeforeModel(t, body)
		if bytes.Contains(prefix, []byte("cache_control")) {
			t.Fatalf("auto mode must not inject cache_control inside prefix/messages: %s", prefix)
		}
		if prevAnthAuto != nil && !bytes.HasPrefix(prefix, prevAnthAuto) {
			t.Fatalf("anthropic auto prefix broken at seq=%d:\nprev: %s\nnext: %s", n, prevAnthAuto, prefix)
		}
		prevAnthAuto = append([]byte(nil), prefix...)
	}

	// 2. Anthropic rolling last-block fallback.
	var prevAnthRolling []byte
	for n := 1; n <= len(events); n++ {
		req, err := session.Render(events[:n])
		if err != nil {
			t.Fatalf("Render[:%d]: %v", n, err)
		}
		if len(req.PendingToolIDs) != 0 {
			continue
		}
		body, err := provider.BuildAnthropicBody(provider.StreamRequest{Rendered: req}, true, anthCaps)
		if err != nil {
			t.Fatalf("BuildAnthropicBody rolling[:%d]: %v", n, err)
		}
		// Root tail must not contain cache_control in rolling fallback mode.
		idx := bytes.Index(body, []byte(`],"model":`))
		if bytes.Contains(body[idx:], []byte("cache_control")) {
			t.Fatalf("rolling mode must not emit root cache_control: %s", body[idx:])
		}
		prefix := wirePrefixBeforeModel(t, body)
		if len(req.Canonical.Messages) > 0 {
			if got := bytes.Count(prefix, []byte(`"cache_control":{"type":"ephemeral"}`)); got != 1 {
				t.Fatalf("seq=%d rolling mode expected exactly 1 cache_control marker, got %d", n, got)
			}
		}
		stripped := bytes.ReplaceAll(prefix, []byte(`,"cache_control":{"type":"ephemeral"}`), nil)
		if prevAnthRolling != nil && !bytes.HasPrefix(stripped, prevAnthRolling) {
			t.Fatalf("anthropic rolling prefix broken at seq=%d:\nprev: %s\nnext: %s", n, prevAnthRolling, stripped)
		}
		prevAnthRolling = append([]byte(nil), stripped...)
	}

	// 3. OpenAI /v1/chat/completions with prompt_cache_key and stream_options.
	oaiCaps := provider.LookupModelCaps("openai", "gpt-5.6-codex")
	var prevOAI []byte
	var wantKey string
	for n := 1; n <= len(events); n++ {
		req, err := session.Render(events[:n])
		if err != nil {
			t.Fatalf("Render[:%d]: %v", n, err)
		}
		if len(req.PendingToolIDs) != 0 {
			continue
		}
		body, err := provider.BuildOpenAIChatBody(provider.StreamRequest{Rendered: req, Effort: "medium"}, oaiCaps, true, true)
		if err != nil {
			t.Fatalf("BuildOpenAIChatBody[:%d]: %v", n, err)
		}
		prefix := wirePrefixBeforeModel(t, body)
		if prevOAI != nil && !bytes.HasPrefix(prefix, prevOAI) {
			t.Fatalf("openai prefix broken at seq=%d:\nprev: %s\nnext: %s", n, prevOAI, prefix)
		}
		prevOAI = append([]byte(nil), prefix...)

		var probe struct {
			PromptCacheKey string `json:"prompt_cache_key"`
			StreamOptions  *struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
		}
		if err := json.Unmarshal(body, &probe); err != nil {
			t.Fatalf("unmarshal openai probe: %v", err)
		}
		if probe.StreamOptions == nil || !probe.StreamOptions.IncludeUsage {
			t.Fatalf("expected stream_options.include_usage=true")
		}
		if wantKey == "" {
			wantKey = probe.PromptCacheKey
		} else if probe.PromptCacheKey != wantKey {
			t.Fatalf("prompt_cache_key drifted across turns: got %q want %q", probe.PromptCacheKey, wantKey)
		}
	}

	// Relay/Ollama compatibility: gating off prompt_cache_key and stream_options omits both fields.
	req, _ := session.Render(events[:2])
	minimalBody, err := provider.BuildOpenAIChatBody(provider.StreamRequest{Rendered: req}, oaiCaps, false, false)
	if err != nil {
		t.Fatalf("BuildOpenAIChatBody minimal: %v", err)
	}
	if bytes.Contains(minimalBody, []byte("prompt_cache_key")) || bytes.Contains(minimalBody, []byte("stream_options")) {
		t.Fatalf("expected gated fields omitted, got: %s", minimalBody)
	}
}

func TestAnthropicSSEStreamingUsageAndLargeDelta(t *testing.T) {
	bigCmd := strings.Repeat("a", 96*1024)
	var gotAPIKey, gotVersion string
	var gotBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAPIKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		gotBody, _ = io.ReadAll(r.Body)

		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)

		write := func(s string) {
			_, _ = io.WriteString(w, s)
			flusher.Flush()
		}
		write(": keepalive comment\r\n\r\n")
		write("event: message_start\r\ndata:{\"type\":\"message_start\",\"message\":{\"model\":\"claude-sonnet-5-5\",\"usage\":{\"input_tokens\":120,\"cache_creation_input_tokens\":500,\"cache_read_input_tokens\":2000,\"output_tokens\":1}}}\r\n\r\n")
		write("event: content_block_start\r\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\r\n\r\n")
		write("event: content_block_delta\r\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"think \"}}\r\n\r\n")
		write("event: content_block_delta\r\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"signature_delta\",\"signature\":\"sig-xyz==\"}}\r\n\r\n")
		write("event: content_block_stop\r\ndata: {\"type\":\"content_block_stop\",\"index\":0}\r\n\r\n")
		write("event: content_block_start\r\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"redacted_thinking\",\"data\":\"Ev8Bred==\"}}\r\n\r\n")
		write("event: content_block_stop\r\ndata: {\"type\":\"content_block_stop\",\"index\":1}\r\n\r\n")
		write("event: content_block_start\r\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\r\n\r\n")
		write("event: content_block_delta\r\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\r\n\r\n")
		write("event: content_block_stop\r\ndata: {\"type\":\"content_block_stop\",\"index\":2}\r\n\r\n")
		// Large >64KB tool input delta + empty {} tool call.
		write("event: content_block_start\r\ndata: {\"type\":\"content_block_start\",\"index\":3,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tu_big\",\"name\":\"bash\",\"input\":{}}}\r\n\r\n")
		write(fmt.Sprintf("event: content_block_delta\r\ndata: {\"type\":\"content_block_delta\",\"index\":3,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"command\\\":\\\"%s\\\"}\"}}\r\n\r\n", bigCmd))
		write("event: content_block_stop\r\ndata: {\"type\":\"content_block_stop\",\"index\":3}\r\n\r\n")
		write("event: content_block_start\r\ndata: {\"type\":\"content_block_start\",\"index\":4,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tu_empty\",\"name\":\"bash\",\"input\":{}}}\r\n\r\n")
		write("event: content_block_stop\r\ndata: {\"type\":\"content_block_stop\",\"index\":4}\r\n\r\n")
		// message_delta updates output_tokens only — must NOT wipe cache read/write counts.
		write("event: message_delta\r\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":77}}\r\n\r\n")
		write("event: message_stop\r\ndata: {\"type\":\"message_stop\"}\r\n\r\n")
	}))
	defer srv.Close()

	events := loadPrefixFixture(t)
	req, _ := session.Render(events[:2])
	client := provider.NewAnthropicClient(provider.AnthropicConfig{
		BaseURL: srv.URL,
		Auth:    provider.NewAnthropicAPIKeyAuth("sk-ant-test"),
		ModelCapsOverride: &provider.ModelCaps{
			Provider:              "anthropic",
			MinCacheTokens:        512,
			MaxBreakpoints:        4,
			SupportsTopLevelCache: true,
			DefaultMaxTokens:      4096,
			Pricing: provider.Pricing{
				InputPerM: 3.0, OutputPerM: 15.0, CacheReadPerM: 0.3, CacheWritePerM: 3.75,
			},
		},
	})

	var sawDone bool
	res, err := client.Stream(context.Background(), provider.StreamRequest{
		Rendered:             req,
		Model:                "claude-sonnet-5-5",
		EstimatedInputTokens: 2500,
	}, func(ev provider.StreamEvent) error {
		if ev.Type == provider.EventDone {
			sawDone = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if !sawDone || gotAPIKey != "sk-ant-test" || gotVersion != "2023-06-01" {
		t.Fatalf("unexpected headers/done: done=%v key=%q ver=%q", sawDone, gotAPIKey, gotVersion)
	}
	if !bytes.Contains(gotBody, []byte(`"cache_control":{"type":"ephemeral"}`)) {
		t.Fatalf("expected top-level cache_control sent: %s", gotBody)
	}
	if len(res.Blocks) != 5 {
		t.Fatalf("expected 5 blocks, got %d", len(res.Blocks))
	}
	if res.Blocks[0].Signature != "sig-xyz==" || string(res.Blocks[1].Data) != `"Ev8Bred=="` {
		t.Fatalf("thinking/redacted_thinking mismatch: %+v %+v", res.Blocks[0], res.Blocks[1])
	}
	if len(res.Blocks[3].Input) <= 96*1024 || string(res.Blocks[4].Input) != `{}` {
		t.Fatalf("tool_use inputs mismatch: big=%d empty=%s", len(res.Blocks[3].Input), res.Blocks[4].Input)
	}
	if res.Usage.InputTokens != 120 || res.Usage.CacheWriteTokens != 500 || res.Usage.CacheReadTokens != 2000 || res.Usage.OutputTokens != 77 {
		t.Fatalf("unexpected normalized usage: %+v", res.Usage)
	}
	if res.Usage.CacheStatus != "hit" || res.Usage.CostUSD <= 0 || res.Usage.ReconcileRatio != 2620.0/2500.0 {
		t.Fatalf("unexpected reconciliation: %+v", res.Usage)
	}
}

func TestOpenAISSEStreamingAndUsageNormalization(t *testing.T) {
	cases := []struct {
		name           string
		usageJSON      string
		wantInput      int
		wantCacheRead  int
		wantOutput     int
	}{
		{
			name:          "openai cached_tokens",
			usageJSON:     `{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":800}}`,
			wantInput:     200,
			wantCacheRead: 800,
			wantOutput:    50,
		},
		{
			name:          "deepseek prompt_cache_hit_tokens",
			usageJSON:     `{"prompt_tokens":1000,"completion_tokens":40,"prompt_cache_hit_tokens":900}`,
			wantInput:     100,
			wantCacheRead: 900,
			wantOutput:    40,
		},
		{
			name:          "clamp negative uncached",
			usageJSON:     `{"prompt_tokens":500,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":600}}`,
			wantInput:     0,
			wantCacheRead: 600,
			wantOutput:    10,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotAuth, gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAuth = r.Header.Get("Authorization")
				gotPath = r.URL.Path
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"model\":\"gpt-5.6\",\"choices\":[{\"delta\":{\"reasoning_content\":\"plan\"}}]}\n\n")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok \"}}]}\n\n")
				// Interleaved tool call deltas across indices 1 and 0.
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"id\":\"c1\",\"function\":{\"name\":\"bash\",\"arguments\":\"\"}}]}}]}\n\n")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c0\",\"function\":{\"name\":\"read\",\"arguments\":\"{\\\"path\\\":\"}}]}}]}\n\n")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"\\\"a.go\\\"}\"}}]}}]}\n\n")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"finish_reason\":\"tool_calls\"}],\"usage\":"+tc.usageJSON+"}\n\n")
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
			}))
			defer srv.Close()

			events := loadPrefixFixture(t)
			req, _ := session.Render(events[:2])
			client := provider.NewOpenAIChatClient(provider.OpenAIConfig{
				BaseURL: srv.URL + "/v1", // ensure /v1/v1 isn't produced
				Auth:    provider.NewBearerAPIKeyAuth("sk-oai-test"),
			})
			res, err := client.Stream(context.Background(), provider.StreamRequest{
				Rendered: req,
				Model:    "gpt-5.6",
			}, nil)
			if err != nil {
				t.Fatalf("Stream: %v", err)
			}
			if gotAuth != "Bearer sk-oai-test" || gotPath != "/v1/chat/completions" {
				t.Fatalf("unexpected request: auth=%q path=%q", gotAuth, gotPath)
			}
			if res.Usage.InputTokens != tc.wantInput || res.Usage.CacheReadTokens != tc.wantCacheRead || res.Usage.OutputTokens != tc.wantOutput {
				t.Fatalf("usage = %+v, want in=%d cache=%d out=%d", res.Usage, tc.wantInput, tc.wantCacheRead, tc.wantOutput)
			}
			if len(res.Blocks) != 4 || res.Blocks[2].ID != "c0" || res.Blocks[3].ID != "c1" || string(res.Blocks[3].Input) != `{}` {
				t.Fatalf("unexpected tool/block order: %+v", res.Blocks)
			}
		})
	}
}

func TestStreamCancelsImmediatelyAndPropagatesHTTP400(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad/v1/messages" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"invalid request"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "event: ping\ndata: {}\n\n")
		flusher.Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()

	events := loadPrefixFixture(t)
	req, _ := session.Render(events[:2])

	badClient := provider.NewAnthropicClient(provider.AnthropicConfig{
		BaseURL: srv.URL + "/bad",
		Auth:    provider.NewAnthropicAPIKeyAuth("k"),
	})
	if _, err := badClient.Stream(context.Background(), provider.StreamRequest{Rendered: req}, nil); err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("expected HTTP 400 error, got %v", err)
	}

	hangClient := provider.NewAnthropicClient(provider.AnthropicConfig{
		BaseURL: srv.URL,
		Auth:    provider.NewAnthropicAPIKeyAuth("k"),
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := hangClient.Stream(ctx, provider.StreamRequest{Rendered: req}, nil)
	if err == nil {
		t.Fatal("expected cancel error")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("stream cancel took too long: %s", time.Since(start))
	}
}

func TestModelCapsAndEnvAuth(t *testing.T) {
	if c := provider.LookupModelCaps("anthropic", "claude-opus-5-6"); c.MinCacheTokens != 512 || c.EffortCacheSafe {
		t.Fatalf("unexpected opus 5.6 caps: %+v", c)
	}
	if c := provider.LookupModelCaps("anthropic", "claude-opus-4-8"); c.MinCacheTokens != 1024 {
		t.Fatalf("unexpected opus 4.8 caps: %+v", c)
	}
	if c := provider.LookupModelCaps("anthropic", "claude-opus-4-7"); c.MinCacheTokens != 2048 {
		t.Fatalf("unexpected opus 4.7 caps: %+v", c)
	}
	if c := provider.LookupModelCaps("anthropic", "claude-haiku-4-5"); c.MinCacheTokens != 4096 {
		t.Fatalf("unexpected haiku 4.5 caps: %+v", c)
	}
	if c := provider.LookupModelCaps("openai", "gpt-5.6"); c.MinCacheTokens != 1024 || !c.SupportsPromptCacheKey || !c.EffortCacheSafe {
		t.Fatalf("unexpected gpt-5.6 caps: %+v", c)
	}
	if c := provider.LookupModelCaps("openai", "unknown-relay-model"); c.SupportsPromptCacheKey || c.EffortCacheSafe || c.SupportsStreamOptions {
		t.Fatalf("expected conservative defaults for unknown relay: %+v", c)
	}

	req, _ := http.NewRequest(http.MethodPost, "http://example.invalid", nil)
	auth := provider.NewBearerEnvAuth("BITMASK_TEST_MISSING_KEY_XYZ")
	if err := auth.Apply(context.Background(), req); err == nil {
		t.Fatal("expected error for missing env key")
	}
	t.Setenv("BITMASK_TEST_MISSING_KEY_XYZ", "secret-val")
	if err := auth.Apply(context.Background(), req); err != nil {
		t.Fatalf("unexpected EnvHeaderAuth error: %v", err)
	}
	if req.Header.Get("Authorization") != "Bearer secret-val" {
		t.Fatalf("unexpected auth header: %q", req.Header.Get("Authorization"))
	}
}

func TestOpenAICompatGeminiBaseURL(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	events := loadPrefixFixture(t)
	req, _ := session.Render(events[:2])
	client := provider.NewOpenAIChatClient(provider.OpenAIConfig{
		BaseURL: srv.URL + "/v1beta/openai/",
		Auth:    provider.NewBearerAPIKeyAuth("gemini-test"),
	})
	if _, err := client.Stream(context.Background(), provider.StreamRequest{Rendered: req, Model: "gemini-2.5-flash"}, nil); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if gotPath != "/v1beta/openai/chat/completions" {
		t.Fatalf("got path %q, want /v1beta/openai/chat/completions", gotPath)
	}
	if c := provider.LookupModelCaps("openai", "gemini-2.5-flash"); !c.SupportsStreamOptions || c.SupportsPromptCacheKey || c.ContextWindow != 1_048_576 {
		t.Fatalf("unexpected gemini-2.5-flash caps: %+v", c)
	}
	if c := provider.LookupModelCaps("openai", "deepseek-chat"); !c.SupportsStreamOptions {
		t.Fatalf("unexpected deepseek-chat caps: %+v", c)
	}
}
