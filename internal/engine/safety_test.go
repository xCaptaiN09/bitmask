package engine_test

import (
	"context"
	"os"
	"os/exec"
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

func TestRedactionHookScrubsLoggedSecrets(t *testing.T) {
	repo := t.TempDir()
	eng, store := newDirectEngine(t, repo)
	snap, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo})
	if err != nil {
		t.Fatal(err)
	}
	fakeKey := "AIzaSyDUMMYTESTKEY000000000000000000000"
	if _, err := eng.RunUserShell(context.Background(), "echo "+fakeKey); err != nil {
		t.Fatal(err)
	}
	log, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	raw, err := os.ReadFile(store.PathFor(snap.SessionID))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), fakeKey) {
		t.Fatal("secret must be redacted before hitting disk")
	}
	if !strings.Contains(string(raw), "[REDACTED:google-api-key]") {
		t.Fatal("redaction marker missing")
	}
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("orig\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-qm", "init")
}

func TestCheckpointCaptureAndUndo(t *testing.T) {
	repo := t.TempDir()
	gitInit(t, repo)

	cfg := config.Config{
		Provider: "anthropic", Model: "claude-sonnet-5-5", Mode: session.ModeGuided,
		Effort: "medium", SessionsDir: filepath.Join(t.TempDir(), "sessions"),
		WorkDir: repo, AutoApprove: true, Checkpoints: true, Redact: true,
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
	if _, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SubmitTurn(context.Background(), "change f.txt"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		snap, _ := eng.Snapshot()
		if !snap.TurnActive {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("turn did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}

	list, err := eng.ListCheckpoints()
	if err != nil || !list.Enabled || len(list.Checkpoints) != 1 {
		t.Fatalf("expected 1 checkpoint: %+v (%v)", list, err)
	}

	// Simulate the turn's file change, then undo.
	if err := os.WriteFile(filepath.Join(repo, "f.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := eng.Undo()
	if err != nil {
		t.Fatal(err)
	}
	if res.Remaining != 0 {
		t.Fatalf("expected 0 remaining, got %d", res.Remaining)
	}
	raw, _ := os.ReadFile(filepath.Join(repo, "f.txt"))
	if string(raw) != "orig\n" {
		t.Fatalf("undo did not restore: %q", raw)
	}
}