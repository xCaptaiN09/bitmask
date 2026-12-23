package engine_test

import (
	"context"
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
	"github.com/xCaptaiN09/bitmask/internal/tools"
)

func newDirectEngine(t *testing.T, repo string) (*engine.Engine, *session.Store) {
	t.Helper()
	cfg := config.Config{
		Provider:    "anthropic",
		Model:       "claude-sonnet-5-5",
		Mode:        session.ModeGuided,
		Effort:      "medium",
		SessionsDir: filepath.Join(t.TempDir(), "sessions"),
		WorkDir:     repo,
		AutoApprove: true,
		Redact:      true,
	}
	store := session.NewStore(cfg.SessionsDir)
	prov := &fakeProvider{name: "anthropic", fn: func(context.Context, int, provider.StreamRequest, func(provider.StreamEvent) error) (provider.StreamResult, error) {
		return provider.StreamResult{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "ok"}}, StopReason: "end_turn"}, nil
	}}
	eng, err := engine.New(engine.Options{Config: cfg, Store: store, Provider: prov,
		Clock: func() time.Time { return time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng, store
}

func TestInstructionsFrozenIntoHeader(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("always use tabs"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng, store := newDirectEngine(t, repo)
	snap, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo})
	if err != nil {
		t.Fatal(err)
	}
	log, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	rendered, err := session.Render(log.Events())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rendered.Body), "always use tabs") {
		t.Fatal("instructions missing from rendered system prompt")
	}
	frozen, err := tools.HeaderSHA256(session.ModeGuided)
	if err != nil {
		t.Fatal(err)
	}
	if rendered.HeaderSHA256 == frozen {
		t.Fatal("header with instructions must differ from bare frozen header")
	}
}

func TestNoInstructionsKeepsFrozenHeader(t *testing.T) {
	repo := t.TempDir()
	eng, store := newDirectEngine(t, repo)
	snap, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo})
	if err != nil {
		t.Fatal(err)
	}
	log, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	rendered, err := session.Render(log.Events())
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := tools.HeaderSHA256(session.ModeGuided)
	if err != nil {
		t.Fatal(err)
	}
	if rendered.HeaderSHA256 != frozen {
		t.Fatalf("bare session header drifted: %s != %s", rendered.HeaderSHA256, frozen)
	}
}

func TestRunUserShellAppendsUserMessage(t *testing.T) {
	repo := t.TempDir()
	eng, store := newDirectEngine(t, repo)
	snap, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo})
	if err != nil {
		t.Fatal(err)
	}
	res, err := eng.RunUserShell(context.Background(), "echo hello-shell")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output, "hello-shell") || res.IsError {
		t.Fatalf("bad shell result: %+v", res)
	}
	log, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	events := log.Events()
	last := events[len(events)-1]
	if last.Type != session.EventUserMessage || !strings.Contains(last.UserMessage.Blocks[0].Text, "hello-shell") {
		t.Fatalf("shell output not logged as user message: %+v", last)
	}
}

func TestInitAgentsDocAndExport(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng, _ := newDirectEngine(t, repo)
	snap, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo})
	if err != nil {
		t.Fatal(err)
	}
	init, err := eng.InitAgentsDoc()
	if err != nil {
		t.Fatal(err)
	}
	if !init.Created || !strings.HasSuffix(init.Path, "AGENTS.md") {
		t.Fatalf("bad init result: %+v", init)
	}
	again, err := eng.InitAgentsDoc()
	if err != nil {
		t.Fatal(err)
	}
	if again.Created {
		t.Fatal("second /init must not overwrite")
	}
	exp, err := eng.ExportMarkdown("")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(exp.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), snap.SessionID) {
		t.Fatal("export missing session id")
	}
}