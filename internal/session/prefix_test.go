package session_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

func loadFixtureEvents(t *testing.T) []session.Event {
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
	if err := session.VerifyChain(events); err != nil {
		t.Fatalf("VerifyChain fixture: %v", err)
	}
	return events
}

func TestByteExactPrefixInvariantAndGoldenSHA256(t *testing.T) {
	events := loadFixtureEvents(t)
	if len(events) == 0 {
		t.Fatal("fixture log is empty")
	}

	goldenPath := filepath.Join("..", "..", "testdata", "prefix", "golden.sha256")
	goldenRaw, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden file: %v", err)
	}
	wantLines := nonEmptyLines(string(goldenRaw))

	var gotLines []string
	var prevBoundaryPrefix []byte
	var prevBoundarySeq int
	var prevReq session.RenderedRequest
	hasPrevBoundary := false

	for n := 1; n <= len(events); n++ {
		req, err := session.Render(events[:n])
		if err != nil {
			t.Fatalf("Render(events[:%d]): %v", n, err)
		}

		// Record header hash once at seq 1.
		if n == 1 {
			gotLines = append(gotLines, fmt.Sprintf("header %s", req.HeaderSHA256))
		}

		// Non-rendered events must not change a single byte.
		if n > 1 && (events[n-1].Type == session.EventUsage || events[n-1].Type == session.EventHandoffMarker) {
			if !bytes.Equal(prevReq.Body, req.Body) {
				t.Fatalf("seq %d (%s) mutated rendered body bytes", n, events[n-1].Type)
			}
		}

		// Inside a multi-tool result batch, earlier tool_result entries must stay
		// a byte-exact prefix of the growing user content array.
		if n > 1 && len(prevReq.PendingToolIDs) > 0 && events[n-2].Type == session.EventToolResult && events[n-1].Type == session.EventToolResult {
			prevOpen := bytes.TrimSuffix(prevReq.Prefix, []byte("]}"))
			if len(prevOpen) == len(prevReq.Prefix) {
				t.Fatalf("seq %d: expected pending tool_result prefix to close with ]}", n-1)
			}
			if !bytes.HasPrefix(req.Prefix, prevOpen) {
				t.Fatalf("seq %d: intra-batch tool_result broke byte-exact prefix\nprev: %s\nnext: %s", n-1, prevOpen, req.Prefix)
			}
		}

		// At every request boundary (session.start or complete turn with no pending tool IDs),
		// render(log[:prev]) must be a byte-exact prefix of render(log[:n]).
		if len(req.PendingToolIDs) == 0 {
			if hasPrevBoundary {
				if !bytes.HasPrefix(req.Prefix, prevBoundaryPrefix) {
					t.Fatalf("seq %d is not prefixed by seq %d:\nprev: %s\nnext: %s", n, prevBoundarySeq, prevBoundaryPrefix, req.Prefix)
				}
			}
			gotLines = append(gotLines, fmt.Sprintf("seq=%d %s", n, req.PrefixSHA256))
			prevBoundaryPrefix = append([]byte(nil), req.Prefix...)
			prevBoundarySeq = n
			hasPrevBoundary = true
		}

		// Re-rendering the same slice must be byte-identical.
		reqAgain, err := session.Render(events[:n])
		if err != nil {
			t.Fatalf("repeat Render(events[:%d]): %v", n, err)
		}
		if !bytes.Equal(req.Body, reqAgain.Body) {
			t.Fatalf("seq %d: Render is non-deterministic", n)
		}
		prevReq = req
	}

	if len(gotLines) != len(wantLines) {
		t.Fatalf("golden line count mismatch: got %d, want %d\ngot:\n%s\nwant:\n%s",
			len(gotLines), len(wantLines), strings.Join(gotLines, "\n"), strings.Join(wantLines, "\n"))
	}
	for i := range wantLines {
		if gotLines[i] != wantLines[i] {
			t.Fatalf("golden hash drift at line %d:\n got: %s\nwant: %s", i+1, gotLines[i], wantLines[i])
		}
	}
}

func TestPrefixDriftDetectedOnSchemaKeyReorder(t *testing.T) {
	events := loadFixtureEvents(t)
	base, err := session.Render(events[:1])
	if err != nil {
		t.Fatalf("Render base: %v", err)
	}

	modified := events[0]
	cp := *modified.SessionStart
	tools := make([]session.ToolDef, len(cp.Tools))
	copy(tools, cp.Tools)
	tools[0].InputSchema = json.RawMessage(`{"properties":{"command":{"type":"string"},"timeout_sec":{"type":"integer"}},"required":["command"],"type":"object"}`)
	cp.Tools = tools
	modified.SessionStart = &cp

	drifted, err := session.Render([]session.Event{modified})
	if err != nil {
		t.Fatalf("Render drifted: %v", err)
	}
	if drifted.HeaderSHA256 == base.HeaderSHA256 {
		t.Fatalf("expected HeaderSHA256 to change when schema key order changes")
	}
}

func TestRenderPreservesKeyOrderAndNoHTMLEscape(t *testing.T) {
	log := session.NewMemoryLog(session.WithClock(fixedClock()))
	if _, err := log.Append(sampleStartEvent(session.ModeFrontier)); err != nil {
		t.Fatalf("append start: %v", err)
	}
	if _, err := log.Append(session.Event{
		Type:        session.EventUserMessage,
		UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "check a < b && c > d"}}},
	}); err != nil {
		t.Fatalf("append user: %v", err)
	}
	if _, err := log.Append(session.Event{
		Type: session.EventAssistantMessage,
		AssistantMessage: &session.MessagePayload{
			Blocks: []session.ContentBlock{
				{Type: session.BlockToolUse, ID: "c1", Name: "bash", Input: json.RawMessage(`{"timeout_sec": 30, "command": "echo ok"}`)},
			},
		},
	}); err != nil {
		t.Fatalf("append assistant: %v", err)
	}

	req, err := session.Render(log.Events())
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !bytes.Contains(req.Body, []byte(`a < b && c > d`)) {
		t.Fatalf("expected HTML characters unescaped, got: %s", req.Body)
	}
	if !bytes.Contains(req.Body, []byte(`{"timeout_sec":30,"command":"echo ok"}`)) {
		t.Fatalf("expected compacted key order preserved, got: %s", req.Body)
	}
}

func TestRenderRejectsMismatchedToolPairing(t *testing.T) {
	log := session.NewMemoryLog(session.WithClock(fixedClock()))
	if _, err := log.Append(sampleStartEvent(session.ModeFrontier)); err != nil {
		t.Fatalf("append start: %v", err)
	}
	if _, err := log.Append(session.Event{
		Type:        session.EventUserMessage,
		UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "run"}}},
	}); err != nil {
		t.Fatalf("append user: %v", err)
	}
	if _, err := log.Append(session.Event{
		Type: session.EventAssistantMessage,
		AssistantMessage: &session.MessagePayload{
			Blocks: []session.ContentBlock{
				{Type: session.BlockToolUse, ID: "c1", Name: "bash", Input: json.RawMessage(`{"command":"ls"}`)},
			},
		},
	}); err != nil {
		t.Fatalf("append assistant: %v", err)
	}

	// Unknown tool_result id.
	badTool := append(log.Events(), session.Event{
		Type:       session.EventToolResult,
		ToolResult: &session.ToolResultPayload{ToolUseID: "wrong", ToolName: "bash", Content: "x"},
	})
	if _, err := session.Render(badTool); err == nil {
		t.Fatalf("expected Render to reject unknown tool_use_id")
	}

	// User message while tool_use is still pending.
	earlyUser := append(log.Events(), session.Event{
		Type:        session.EventUserMessage,
		UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "interrupt"}}},
	})
	if _, err := session.Render(earlyUser); err == nil {
		t.Fatalf("expected Render to reject user message with pending tool_use")
	}
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
