package eval_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/eval"
	"github.com/xCaptaiN09/bitmask/internal/session"
	"github.com/xCaptaiN09/bitmask/internal/tools"
)

func TestEvalReplayGoldenTasks(t *testing.T) {
	tasksDir := filepath.Join("..", "..", "testdata", "eval")
	report, err := eval.Run(context.Background(), eval.Config{
		TasksDir:       tasksDir,
		Mode:           eval.ModeReplay,
		MinCacheHit:    0.5,
		MaxWastedRatio: 0.5,
	})
	if err != nil {
		t.Fatalf("eval.Run: %v", err)
	}
	if !report.OK || report.Passed != 5 || report.Failed != 0 || report.PrefixFailures != 0 {
		t.Fatalf("unexpected report:\n%s", eval.FormatTable(report))
	}

	var sawFailRecover bool
	var sawFrontier bool
	for _, tr := range report.Tasks {
		if !tr.PrefixOK || !tr.Passed {
			t.Fatalf("task %s failed: %+v", tr.ID, tr)
		}
		if tr.ID == "03-fail-and-recover" {
			sawFailRecover = true
			if tr.WastedTokenRatio <= 0 || tr.WastedTokenRatio >= 1 {
				t.Fatalf("expected 0 < wasted ratio < 1 for 03-fail-and-recover, got %v", tr.WastedTokenRatio)
			}
		}
		if tr.ID == "05-frontier-mode" {
			sawFrontier = true
			if tr.Mode != session.ModeFrontier {
				t.Fatalf("expected frontier mode for 05-frontier-mode, got %q", tr.Mode)
			}
		}
	}
	if !sawFailRecover || !sawFrontier {
		t.Fatalf("missing expected starter tasks in report")
	}

	// Verify JSON formatting round-trips cleanly.
	raw, err := eval.FormatJSON(report)
	if err != nil {
		t.Fatalf("FormatJSON: %v", err)
	}
	var decoded eval.Report
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode JSON report: %v", err)
	}
	if decoded.Passed != 5 {
		t.Fatalf("decoded JSON passed=%d want 5", decoded.Passed)
	}
}

func TestEvalRegressionGateFailure(t *testing.T) {
	tasksDir := filepath.Join("..", "..", "testdata", "eval")
	report, err := eval.Run(context.Background(), eval.Config{
		TasksDir:   tasksDir,
		Mode:       eval.ModeReplay,
		MaxCostUSD: 0.0001,
	})
	if err != nil {
		t.Fatalf("eval.Run: %v", err)
	}
	if report.OK || len(report.GateFailures) == 0 {
		t.Fatalf("expected max-cost gate failure, got %+v", report)
	}
}

func TestCassetteVolatileFallback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "volatile.ndjson")
	log, err := session.OpenLog(path)
	if err != nil {
		t.Fatalf("OpenLog: %v", err)
	}
	sys, _ := tools.SystemBlocks(session.ModeFrontier)
	defs, _ := tools.ToolsForMode(session.ModeFrontier)
	_, _ = log.Append(session.Event{
		Type: session.EventSessionStart,
		SessionStart: &session.SessionStartPayload{
			SessionID: "v1", Mode: session.ModeFrontier, Provider: "openai", Model: "gpt-5.6", System: sys, Tools: defs,
		},
	})
	_, _ = log.Append(session.Event{
		Type:        session.EventUserMessage,
		UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "date"}}},
	})
	_, _ = log.Append(session.Event{
		Type: session.EventAssistantMessage,
		AssistantMessage: &session.MessagePayload{Blocks: []session.ContentBlock{
			{Type: session.BlockToolUse, ID: "c1", Name: "bash", Input: json.RawMessage(`{"command":"date"}`)},
		}},
	})
	argsHash := tools.CommandHash(`{"command":"date"}`)
	_, _ = log.Append(session.Event{
		Type: session.EventToolResult,
		ToolResult: &session.ToolResultPayload{
			ToolUseID: "c1",
			ToolName:  "bash",
			Content:   "2026-12-23T06:00:00Z",
			Meta:      &session.ToolResultMeta{ArgsHash: argsHash, Volatile: true},
		},
	})
	_ = log.Close()

	cassette, err := eval.LoadCassette(path)
	if err != nil {
		t.Fatalf("LoadCassette: %v", err)
	}
	res, ok := cassette.VolatileInterceptor(tools.CallRequest{Name: "bash", Input: json.RawMessage(`{ "command": "date" }`)})
	if !ok || !strings.Contains(res.Content, "2026-12-23") {
		t.Fatalf("expected volatile fallback hit, got ok=%v res=%+v", ok, res)
	}
	if _, ok := cassette.VolatileInterceptor(tools.CallRequest{Name: "bash", Input: json.RawMessage(`{"command":"echo live"}`)}); ok {
		t.Fatalf("non-volatile args should execute live")
	}
}

func TestEvalFlagNameConsistency(t *testing.T) {
	// Ensure task loader rejects missing/empty dirs cleanly.
	if _, err := eval.LoadTasks(t.TempDir()); err == nil {
		t.Fatal("expected error for empty tasks dir")
	}
	// Ensure big.log fixture actually exceeds the 16KB base spill threshold.
	info, err := os.Stat(filepath.Join("..", "..", "testdata", "eval", "04-large-spill", "repo", "big.log"))
	if err != nil {
		t.Fatalf("stat big.log: %v", err)
	}
	if info.Size() <= 16*1024 {
		t.Fatalf("big.log (%d bytes) must exceed 16KB spill threshold", info.Size())
	}
}
