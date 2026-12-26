package engine_test

import (
	"path/filepath"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/engine"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// TestPersistsLastUsedSelections drives the real engine through explicit
// switches and verifies each one lands in last.json, then verifies a fresh
// config.Load recalls them — the restart-memory contract.
func TestPersistsLastUsedSelections(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateDir)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"BITMASK_PROVIDER", "BITMASK_MODEL", "BITMASK_EFFORT", "BITMASK_MODE", "BITMASK_BASE_URL", "BITMASK_API_KEY", "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY"} {
		t.Setenv(k, "")
	}
	lastPath := config.DefaultLastPath()

	dir := t.TempDir()
	cfg := config.Config{
		Provider:    "anthropic",
		Model:       "claude-sonnet-4-6",
		Effort:      "medium",
		Mode:        session.ModeGuided,
		SessionsDir: filepath.Join(dir, "sessions"),
		WorkDir:     dir,
		LastPath:    lastPath,
	}
	eng, err := engine.New(engine.Options{Config: cfg, Provider: &fakeProvider{name: "anthropic"}})
	if err != nil {
		t.Fatalf("engine.New: %v", err)
	}
	if _, err := eng.StartSession(protocol.SessionStartParams{
		Mode: cfg.Mode, Model: cfg.Model, Effort: cfg.Effort, RepoPath: dir,
	}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}

	load := func() config.LastState {
		t.Helper()
		st, exists, err := config.LoadLast(lastPath)
		if err != nil || !exists {
			t.Fatalf("LoadLast: exists=%v err=%v", exists, err)
		}
		return st
	}

	if _, err := eng.SetModel("claude-opus-4-6", false); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	if st := load(); st.Models["anthropic"] != "claude-opus-4-6" {
		t.Fatalf("model not persisted: %+v", st)
	}

	if _, err := eng.SetEffort("high", false); err != nil {
		t.Fatalf("SetEffort: %v", err)
	}
	if st := load(); st.Efforts["anthropic"] != "high" {
		t.Fatalf("effort not persisted: %+v", st)
	}

	if _, err := eng.SetMode(session.ModeFrontier); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	if st := load(); st.Mode != "frontier" {
		t.Fatalf("mode not persisted: %+v", st)
	}

	if _, err := eng.SetPermissions("auto"); err != nil {
		t.Fatalf("SetPermissions: %v", err)
	}
	if st := load(); st.Permissions != "auto" {
		t.Fatalf("permissions not persisted: %+v", st)
	}

	if _, err := eng.SetSandbox("read-only"); err != nil {
		t.Fatalf("SetSandbox: %v", err)
	}
	if st := load(); st.Sandbox != "read-only" {
		t.Fatalf("sandbox not persisted: %+v", st)
	}

	if _, err := eng.SetThinking(true); err != nil {
		t.Fatalf("SetThinking: %v", err)
	}
	if st := load(); st.Thinking == nil || !*st.Thinking {
		t.Fatalf("thinking not persisted: %+v", st)
	}

	// Switch to gemini: provider remembered, gemini gets its own model slot.
	if _, err := eng.SwitchProvider("gemini"); err != nil {
		t.Fatalf("SwitchProvider gemini: %v", err)
	}
	st := load()
	if st.Provider != "gemini" || st.Models["gemini"] != "gemini-2.5-flash" {
		t.Fatalf("provider switch not persisted: %+v", st)
	}
	if st.Models["anthropic"] != "claude-opus-4-6" {
		t.Fatalf("anthropic model slot clobbered: %+v", st)
	}

	if _, err := eng.SetModel("gemini-2.5-pro", false); err != nil {
		t.Fatalf("SetModel gemini: %v", err)
	}

	// Switch back: anthropic's last model AND effort are recalled per provider.
	res, err := eng.SwitchProvider("anthropic")
	if err != nil {
		t.Fatalf("SwitchProvider anthropic: %v", err)
	}
	if res.Snapshot.Model != "claude-opus-4-6" || res.Snapshot.Effort != "high" {
		t.Fatalf("per-provider recall failed: %+v", res.Snapshot)
	}

	// Restart simulation: a fresh Load starts exactly where the user left off.
	fresh, err := config.Load("")
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if fresh.Provider != "anthropic" || fresh.Model != "claude-opus-4-6" || fresh.Effort != "high" ||
		fresh.Mode != session.ModeFrontier || fresh.Permissions != "auto" || fresh.Sandbox != "read-only" || !fresh.ShowThinking {
		t.Fatalf("restart did not recall last settings: %+v", fresh)
	}
}

// TestNoLastPathWritesNothing guards headless/eval engines: with no LastPath
// configured, selections must not touch the user's real state file.
func TestNoLastPathWritesNothing(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	cfg := config.Config{
		Provider: "anthropic", Model: "claude-sonnet-4-6", Effort: "medium",
		Mode: session.ModeGuided, SessionsDir: filepath.Join(dir, "sessions"),
		WorkDir: dir, AutoApprove: true,
	}
	eng, err := engine.New(engine.Options{Config: cfg, Provider: &fakeProvider{name: "anthropic"}})
	if err != nil {
		t.Fatalf("engine.New: %v", err)
	}
	if _, err := eng.StartSession(protocol.SessionStartParams{
		Mode: cfg.Mode, Model: cfg.Model, Effort: cfg.Effort, RepoPath: dir,
	}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if _, err := eng.SetModel("claude-opus-4-6", false); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	if _, err := eng.SetThinking(true); err != nil {
		t.Fatalf("SetThinking: %v", err)
	}
	if _, exists, _ := config.LoadLast(config.DefaultLastPath()); exists {
		t.Fatal("engine with empty LastPath wrote a state file")
	}
}
