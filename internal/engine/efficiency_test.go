package engine_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/engine"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

func waitIdle(t *testing.T, eng *engine.Engine) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		snap, err := eng.Snapshot()
		if err == nil && !snap.TurnActive {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("turn did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestProgressBreakerSteersThenAborts(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "f.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Provider: "anthropic", Model: "claude-sonnet-5-5", Mode: session.ModeGuided,
		Effort: "medium", SessionsDir: filepath.Join(t.TempDir(), "sessions"),
		WorkDir: repo, AutoApprove: true,
	}
	store := session.NewStore(cfg.SessionsDir)
	// Always emit the same failing edit (old_string absent).
	prov := &fakeProvider{name: "anthropic", fn: func(_ context.Context, call int, _ provider.StreamRequest, _ func(provider.StreamEvent) error) (provider.StreamResult, error) {
		return provider.StreamResult{
			Blocks: []session.ContentBlock{{
				Type: session.BlockToolUse, ID: "t" + string(rune('0'+call)), Name: "edit",
				Input: json.RawMessage(`{"path":"f.txt","old_string":"NOPE","new_string":"x"}`),
			}},
			StopReason: "tool_use",
		}, nil
	}}
	eng, err := engine.New(engine.Options{Config: cfg, Store: store, Provider: prov})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	snap, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SubmitTurn(context.Background(), "fix it"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, eng)

	log, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	var steerCount int
	for _, ev := range log.Events() {
		if ev.Type == session.EventUserMessage && strings.Contains(ev.UserMessage.Blocks[0].Text, "progress breaker") {
			steerCount++
		}
	}
	if steerCount == 0 {
		t.Fatal("breaker steering message missing from log")
	}
	// 5th identical failure aborts: at most 5 tool results.
	toolResults := 0
	for _, ev := range log.Events() {
		if ev.Type == session.EventToolResult {
			toolResults++
		}
	}
	if toolResults > 5 {
		t.Fatalf("breaker must abort by 5 failures, got %d tool results", toolResults)
	}
}

func TestCompletionGateRetriesThenStops(t *testing.T) {
	repo := t.TempDir()
	cfg := config.Config{
		Provider: "anthropic", Model: "claude-sonnet-5-5", Mode: session.ModeGuided,
		Effort: "medium", SessionsDir: filepath.Join(t.TempDir(), "sessions"),
		WorkDir: repo, AutoApprove: true, VerifyCommand: "echo gate-fail-output; exit 1",
	}
	store := session.NewStore(cfg.SessionsDir)
	prov := &fakeProvider{name: "anthropic", fn: func(context.Context, int, provider.StreamRequest, func(provider.StreamEvent) error) (provider.StreamResult, error) {
		return provider.StreamResult{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "done"}}, StopReason: "end_turn"}, nil
	}}
	eng, err := engine.New(engine.Options{Config: cfg, Store: store, Provider: prov})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	snap, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SubmitTurn(context.Background(), "do it"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, eng)

	log, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	gateNotes := 0
	for _, ev := range log.Events() {
		if ev.Type == session.EventUserMessage && strings.Contains(ev.UserMessage.Blocks[0].Text, "completion gate") {
			gateNotes++
			if !strings.Contains(ev.UserMessage.Blocks[0].Text, "gate-fail-output") {
				t.Fatal("gate output missing from feedback")
			}
		}
	}
	if gateNotes != 2 {
		t.Fatalf("expected exactly 2 gate retries, got %d", gateNotes)
	}
}

func TestDiagnosticsAfterBadGoEdit(t *testing.T) {
	repo := t.TempDir()
	src := "package main\n\nfunc main() {}\n"
	if err := os.WriteFile(filepath.Join(repo, "bad.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Provider: "anthropic", Model: "claude-sonnet-5-5", Mode: session.ModeGuided,
		Effort: "medium", SessionsDir: filepath.Join(t.TempDir(), "sessions"),
		WorkDir: repo, AutoApprove: true, Diagnostics: "auto",
	}
	store := session.NewStore(cfg.SessionsDir)
	calls := 0
	prov := &fakeProvider{name: "anthropic", fn: func(_ context.Context, _ int, _ provider.StreamRequest, _ func(provider.StreamEvent) error) (provider.StreamResult, error) {
		calls++
		if calls == 1 {
			return provider.StreamResult{
				Blocks: []session.ContentBlock{{
					Type: session.BlockToolUse, ID: "t1", Name: "edit",
					Input: json.RawMessage(`{"path":"bad.go","old_string":"func main() {}","new_string":"func main( {"}`),
				}},
				StopReason: "tool_use",
			}, nil
		}
		return provider.StreamResult{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "ok"}}, StopReason: "end_turn"}, nil
	}}
	eng, err := engine.New(engine.Options{Config: cfg, Store: store, Provider: prov})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	snap, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SubmitTurn(context.Background(), "edit"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, eng)

	log, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	found := false
	for _, ev := range log.Events() {
		if ev.Type == session.EventToolResult && strings.Contains(ev.ToolResult.Content, "[diagnostics") {
			found = true
		}
	}
	if !found {
		t.Fatal("syntax diagnostics missing after bad go edit")
	}
}