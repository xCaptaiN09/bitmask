package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

func isolateState(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"BITMASK_PROVIDER", "BITMASK_MODEL", "BITMASK_EFFORT", "BITMASK_MODE", "BITMASK_BASE_URL", "BITMASK_API_KEY", "BITMASK_SANDBOX", "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY"} {
		t.Setenv(k, "")
	}
	return config.DefaultLastPath()
}

func TestLastStateRoundTripAndPermissions(t *testing.T) {
	path := isolateState(t)
	show := true
	st := config.LastState{
		Provider:    "codex",
		Models:      map[string]string{"codex": "gpt-6.3-astra"},
		Efforts:     map[string]string{"codex": "ultra"},
		Mode:        "frontier",
		Permissions: "auto",
		Sandbox:     "workspace-write",
		Thinking:    &show,
	}
	if err := config.SaveLast(path, st); err != nil {
		t.Fatalf("SaveLast: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 last state, got %v %v", info, err)
	}
	got, exists, err := config.LoadLast(path)
	if err != nil || !exists {
		t.Fatalf("LoadLast: %v exists=%v", err, exists)
	}
	if got.Provider != "codex" || got.Models["codex"] != "gpt-6.3-astra" || got.Efforts["codex"] != "ultra" ||
		got.Mode != "frontier" || got.Permissions != "auto" || got.Sandbox != "workspace-write" || got.Thinking == nil || !*got.Thinking {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
}

func TestRememberMergesFields(t *testing.T) {
	path := isolateState(t)
	if err := config.RememberSelection(path, "codex", "gpt-6.3-astra", "high", "guided"); err != nil {
		t.Fatalf("RememberSelection: %v", err)
	}
	if err := config.Remember(path, func(st *config.LastState) { st.Permissions = "full" }); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if err := config.RememberSelection(path, "antigravity", "gemini-helium-xhigh", "xhigh", ""); err != nil {
		t.Fatalf("RememberSelection 2: %v", err)
	}
	got, _, _ := config.LoadLast(path)
	if got.Provider != "antigravity" || got.Permissions != "full" ||
		got.Models["codex"] != "gpt-6.3-astra" || got.Models["antigravity"] != "gemini-helium-xhigh" ||
		got.Efforts["codex"] != "high" || got.Efforts["antigravity"] != "xhigh" || got.Mode != "guided" {
		t.Fatalf("merge lost fields: %+v", got)
	}
}

func TestLoadRecallsLastUsedOverFileDefaults(t *testing.T) {
	path := isolateState(t)
	cfgPath := config.DefaultConfigPath()
	if err := config.SaveFile(cfgPath, config.FileConfig{
		Provider: "anthropic", Model: "claude-sonnet-4-6", Effort: "low", Mode: "guided",
	}); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	if err := config.RememberSelection(path, "codex", "gpt-6.3-astra", "ultra", "frontier"); err != nil {
		t.Fatalf("RememberSelection: %v", err)
	}
	show := true
	if err := config.Remember(path, func(st *config.LastState) {
		st.Permissions = "auto"
		st.Sandbox = "read-only"
		st.Thinking = &show
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider != "codex" || cfg.Model != "gpt-6.3-astra" || cfg.Effort != "ultra" ||
		cfg.Mode != session.ModeFrontier || cfg.Permissions != "auto" || cfg.Sandbox != "read-only" || !cfg.ShowThinking {
		t.Fatalf("last-used not recalled: %+v", cfg)
	}
	if cfg.APIKey != "" {
		t.Fatalf("anthropic file key leaked into codex: %+v", cfg)
	}

	// Env still wins over last-used.
	t.Setenv("BITMASK_PROVIDER", "anthropic")
	t.Setenv("BITMASK_MODEL", "env-model")
	cfg2, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load env: %v", err)
	}
	if cfg2.Provider != "anthropic" || cfg2.Model != "env-model" {
		t.Fatalf("env must outrank last-used: %+v", cfg2)
	}
}

func TestLoadPerProviderModelIsolation(t *testing.T) {
	path := isolateState(t)
	if err := config.RememberSelection(path, "codex", "gpt-6.3-astra", "high", ""); err != nil {
		t.Fatalf("RememberSelection codex: %v", err)
	}
	if err := config.RememberSelection(path, "antigravity", "gemini-helium-xhigh", "xhigh", ""); err != nil {
		t.Fatalf("RememberSelection antigravity: %v", err)
	}
	// Force codex via env: must recall codex model, never antigravity's.
	t.Setenv("BITMASK_PROVIDER", "codex")
	cfg, err := config.Load(config.DefaultConfigPath())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Model != "gpt-6.3-astra" || cfg.Effort != "high" {
		t.Fatalf("cross-provider model leak: %+v", cfg)
	}
}

func TestLoadCorruptLastStateFallsBackToFile(t *testing.T) {
	path := isolateState(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := config.DefaultConfigPath()
	if err := config.SaveFile(cfgPath, config.FileConfig{Provider: "anthropic", Model: "claude-sonnet-4-6"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("corrupt last state must not block startup: %v", err)
	}
	if cfg.Provider != "anthropic" || cfg.Model != "claude-sonnet-4-6" {
		t.Fatalf("expected file defaults after corrupt last state: %+v", cfg)
	}
	// Self-heal: next Remember overwrites the corrupt file.
	if err := config.RememberSelection(path, "codex", "gpt-6-astra", "", ""); err != nil {
		t.Fatalf("Remember after corrupt: %v", err)
	}
	got, _, err := config.LoadLast(path)
	if err != nil || got.Provider != "codex" {
		t.Fatalf("self-heal failed: %+v %v", got, err)
	}
}

func TestPresetIDFor(t *testing.T) {
	isolateState(t)
	if id := config.PresetIDFor(config.Config{Provider: "codex"}); id != "codex" {
		t.Fatalf("codex id: %s", id)
	}
	if id := config.PresetIDFor(config.Config{Provider: "openai", BaseURL: "https://openrouter.ai/api/v1"}); id != "openrouter" {
		t.Fatalf("openrouter id: %s", id)
	}
	if id := config.PresetIDFor(config.Config{Provider: "openai", BaseURL: "https://relay.example/v1"}); id != "openai@https://relay.example/v1" {
		t.Fatalf("relay id: %s", id)
	}
	if p := config.PresetByID("custom"); p == nil || !p.NeedsURL {
		t.Fatalf("custom preset resolution: %+v", p)
	}
}
