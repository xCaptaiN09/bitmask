package session_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

func fixedClock() func() time.Time {
	t := time.Date(2026, 12, 23, 5, 30, 0, 0, time.UTC)
	return func() time.Time {
		cur := t
		t = t.Add(time.Second)
		return cur
	}
}

func sampleStartEvent(mode session.Mode) session.Event {
	return session.Event{
		Type: session.EventSessionStart,
		SessionStart: &session.SessionStartPayload{
			SessionID: "sess-test-001",
			Mode:      mode,
			Provider:  "anthropic",
			Model:     "claude-sonnet-test",
			MaxTokens: 4096,
			System: []session.TextBlock{
				{Type: session.BlockText, Text: "You are a concise coding agent."},
			},
			Tools: []session.ToolDef{
				{
					Name:        "bash",
					Description: "Run shell commands.",
					InputSchema: json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"},"timeout_sec":{"type":"integer"}},"required":["command"]}`),
				},
				{
					Name:        "invoke",
					Description: "Invoke a harness-validated skill.",
					InputSchema: json.RawMessage(`{"type":"object","properties":{"skill":{"type":"string"},"args":{"type":"object"}},"required":["skill"]}`),
				},
			},
		},
	}
}

func TestLogRoundTripAndChainVerify(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "session.ndjson")
	log, err := session.OpenLog(path, session.WithClock(fixedClock()))
	if err != nil {
		t.Fatalf("OpenLog: %v", err)
	}

	if _, err := log.Append(sampleStartEvent(session.ModeFrontier)); err != nil {
		t.Fatalf("append start: %v", err)
	}
	if _, err := log.Append(session.Event{
		Type:        session.EventUserMessage,
		UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "check go version"}}},
	}); err != nil {
		t.Fatalf("append user: %v", err)
	}

	// Ensure lines larger than bufio.Scanner's 64KB default round-trip cleanly.
	bigText := strings.Repeat("x", 96*1024)
	if _, err := log.Append(session.Event{
		Type: session.EventAssistantMessage,
		AssistantMessage: &session.MessagePayload{
			Blocks: []session.ContentBlock{
				{Type: session.BlockThinking, Thinking: "plan", Signature: "sig-abc"},
				{Type: session.BlockToolUse, ID: "call_1", Name: "bash", Input: json.RawMessage(`{"command":"go version"}`)},
			},
		},
	}); err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	exitZero := 0
	if _, err := log.Append(session.Event{
		Type: session.EventToolResult,
		ToolResult: &session.ToolResultPayload{
			ToolUseID: "call_1",
			ToolName:  "bash",
			Content:   bigText,
			Meta:      &session.ToolResultMeta{ExitCode: &exitZero, ArgsHash: "abc123", Diff: "--- a\n+++ b\n"},
		},
	}); err != nil {
		t.Fatalf("append tool result: %v", err)
	}
	if err := log.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := session.OpenLog(path)
	if err != nil {
		t.Fatalf("reopen OpenLog: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	if got := reopened.Len(); got != 4 {
		t.Fatalf("expected 4 events, got %d", got)
	}
	events := reopened.Events()
	if events[3].ToolResult == nil || len(events[3].ToolResult.Content) != len(bigText) {
		t.Fatalf("large tool_result content did not round-trip intact")
	}
	if err := session.VerifyChain(events); err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}

	req, err := session.Render(events)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if bytes.Contains(req.Body, []byte("abc123")) || bytes.Contains(req.Body, []byte("--- a")) {
		t.Fatalf("tool_result Meta leaked into rendered request body")
	}
}

func TestLogCorruptionDetected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.ndjson")
	log, err := session.OpenLog(path, session.WithClock(fixedClock()))
	if err != nil {
		t.Fatalf("OpenLog: %v", err)
	}
	if _, err := log.Append(sampleStartEvent(session.ModeGuided)); err != nil {
		t.Fatalf("append start: %v", err)
	}
	if _, err := log.Append(session.Event{
		Type:        session.EventUserMessage,
		UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "hello"}}},
	}); err != nil {
		t.Fatalf("append user: %v", err)
	}
	if err := log.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}

	// Tamper content without updating hash.
	tampered := bytes.Replace(raw, []byte("hello"), []byte("jello"), 1)
	tamperedPath := filepath.Join(t.TempDir(), "tampered.ndjson")
	if err := os.WriteFile(tamperedPath, tampered, 0o600); err != nil {
		t.Fatalf("WriteFile tampered: %v", err)
	}
	if _, err := session.OpenLog(tamperedPath); err == nil {
		t.Fatalf("expected OpenLog to fail on tampered content")
	}

	// Insert blank line in the middle.
	blankPath := filepath.Join(t.TempDir(), "blank.ndjson")
	withBlank := bytes.Replace(raw, []byte("\n{"), []byte("\n\n{"), 1)
	if err := os.WriteFile(blankPath, withBlank, 0o600); err != nil {
		t.Fatalf("WriteFile blank: %v", err)
	}
	if _, err := session.OpenLog(blankPath); err == nil {
		t.Fatalf("expected OpenLog to fail on blank line")
	}
}

func TestLogRejectsInvalidSequenceAndDuplicateStart(t *testing.T) {
	log := session.NewMemoryLog(session.WithClock(fixedClock()))
	if _, err := log.Append(session.Event{
		Type:        session.EventUserMessage,
		UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "oops"}}},
	}); err == nil {
		t.Fatalf("expected error when first event is not session.start")
	}

	if _, err := log.Append(sampleStartEvent(session.ModeGuided)); err != nil {
		t.Fatalf("append start: %v", err)
	}
	if _, err := log.Append(sampleStartEvent(session.ModeGuided)); err == nil {
		t.Fatalf("expected error on duplicate session.start")
	}
}

func TestPreAppendHookRunsBeforeHashing(t *testing.T) {
	hook := func(ev session.Event) (session.Event, error) {
		if ev.Type == session.EventToolResult && ev.ToolResult != nil {
			cp := *ev.ToolResult
			cp.Content = strings.ReplaceAll(cp.Content, "sk-live-secret", "$SEC:api_key_1")
			ev.ToolResult = &cp
		}
		return ev, nil
	}

	log := session.NewMemoryLog(session.WithClock(fixedClock()), session.WithPreAppendHook(hook))
	if _, err := log.Append(sampleStartEvent(session.ModeFrontier)); err != nil {
		t.Fatalf("append start: %v", err)
	}
	if _, err := log.Append(session.Event{
		Type:        session.EventUserMessage,
		UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "inspect env"}}},
	}); err != nil {
		t.Fatalf("append user: %v", err)
	}
	if _, err := log.Append(session.Event{
		Type: session.EventAssistantMessage,
		AssistantMessage: &session.MessagePayload{
			Blocks: []session.ContentBlock{{Type: session.BlockToolUse, ID: "c1", Name: "bash", Input: json.RawMessage(`{"command":"env"}`)}},
		},
	}); err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	res, err := log.Append(session.Event{
		Type: session.EventToolResult,
		ToolResult: &session.ToolResultPayload{
			ToolUseID: "c1",
			ToolName:  "bash",
			Content:   "API_KEY=sk-live-secret",
		},
	})
	if err != nil {
		t.Fatalf("append tool result: %v", err)
	}
	if res.ToolResult.Content != "API_KEY=$SEC:api_key_1" {
		t.Fatalf("expected redacted content, got %q", res.ToolResult.Content)
	}
	if err := session.VerifyChain(log.Events()); err != nil {
		t.Fatalf("chain must verify over redacted event: %v", err)
	}
}

func TestEmptyContentFieldsPreserved(t *testing.T) {
	textJSON, err := json.Marshal(session.ContentBlock{Type: session.BlockText, Text: ""})
	if err != nil {
		t.Fatalf("marshal text block: %v", err)
	}
	if string(textJSON) != `{"type":"text","text":""}` {
		t.Fatalf("unexpected text block JSON: %s", textJSON)
	}

	resJSON, err := json.Marshal(session.ContentBlock{Type: session.BlockToolResult, ToolUseID: "call_1", Content: ""})
	if err != nil {
		t.Fatalf("marshal tool_result block: %v", err)
	}
	if string(resJSON) != `{"type":"tool_result","tool_use_id":"call_1","content":""}` {
		t.Fatalf("unexpected tool_result block JSON: %s", resJSON)
	}
}

func TestSummarizeUsage(t *testing.T) {
	log := session.NewMemoryLog(session.WithClock(fixedClock()))
	if _, err := log.Append(sampleStartEvent(session.ModeGuided)); err != nil {
		t.Fatalf("append start: %v", err)
	}
	for _, u := range []*session.UsagePayload{
		{Turn: 1, Model: "m", InputTokens: 1000, OutputTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 1000, EstimatedInputTokens: 1800, CostUSD: 0.01},
		{Turn: 2, Model: "m", InputTokens: 200, OutputTokens: 50, CacheReadTokens: 1800, CacheWriteTokens: 0, EstimatedInputTokens: 2200, CostUSD: 0.004},
	} {
		if _, err := log.Append(session.Event{Type: session.EventUsage, Usage: u}); err != nil {
			t.Fatalf("append usage: %v", err)
		}
	}

	s := session.SummarizeUsage(log.Events())
	if s.Turns != 2 || s.InputTokens != 1200 || s.OutputTokens != 150 || s.CacheReadTokens != 1800 || s.CacheWriteTokens != 1000 {
		t.Fatalf("unexpected summary totals: %+v", s)
	}
	if got, want := s.CacheHitRatio, 1800.0/4000.0; got != want {
		t.Fatalf("CacheHitRatio = %v, want %v", got, want)
	}
	if got, want := s.ReconcileRatio, 4000.0/4000.0; got != want {
		t.Fatalf("ReconcileRatio = %v, want %v", got, want)
	}
}

func TestThinkingAndRedactedThinkingRoundTripVerbatim(t *testing.T) {
	path := filepath.Join(t.TempDir(), "thinking.ndjson")
	log, err := session.OpenLog(path, session.WithClock(fixedClock()))
	if err != nil {
		t.Fatalf("OpenLog: %v", err)
	}
	start := sampleStartEvent(session.ModeFrontier)
	start.SessionStart.RepoPath = "/home/dev/repo-secret-path"
	if _, err := log.Append(start); err != nil {
		t.Fatalf("append start: %v", err)
	}
	if _, err := log.Append(session.Event{
		Type:        session.EventUserMessage,
		UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "solve"}}},
	}); err != nil {
		t.Fatalf("append user: %v", err)
	}
	if _, err := log.Append(session.Event{
		Type: session.EventAssistantMessage,
		AssistantMessage: &session.MessagePayload{
			Blocks: []session.ContentBlock{
				{Type: session.BlockThinking, Thinking: "step 1", Signature: "sig-opaque-123=="},
				{Type: session.BlockRedactedThinking, Data: json.RawMessage(`"Ev8Bredacted=="`)},
				{Type: session.BlockText, Text: "done"},
			},
		},
	}); err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	if err := log.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := session.OpenLog(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	events := reopened.Events()
	if events[0].SessionStart.RepoPath != "/home/dev/repo-secret-path" {
		t.Fatalf("repo_path did not persist: %q", events[0].SessionStart.RepoPath)
	}
	req, err := session.Render(events)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if bytes.Contains(req.Body, []byte("repo-secret-path")) || bytes.Contains(req.Body, []byte("sess-test-001")) {
		t.Fatalf("session metadata leaked into rendered wire JSON: %s", req.Body)
	}
	for _, want := range []string{
		`"type":"thinking","thinking":"step 1","signature":"sig-opaque-123=="`,
		`"type":"redacted_thinking","data":"Ev8Bredacted=="`,
	} {
		if !bytes.Contains(req.Body, []byte(want)) {
			t.Fatalf("missing verbatim thinking block %s in %s", want, req.Body)
		}
	}
}
