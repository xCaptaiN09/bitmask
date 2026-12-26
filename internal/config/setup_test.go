package config_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

func TestConfigFileSaveLoadAndPrecedence(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("BITMASK_PROVIDER", "")
	t.Setenv("BITMASK_MODEL", "")
	t.Setenv("BITMASK_EFFORT", "")
	t.Setenv("BITMASK_API_KEY", "")
	t.Setenv("BITMASK_BASE_URL", "")
	t.Setenv("BITMASK_MODE", "")
	t.Setenv("BITMASK_ROLLING_CACHE", "")

	cfgPath := config.DefaultConfigPath()
	if !strings.HasPrefix(cfgPath, xdg) {
		t.Fatalf("expected XDG config path under %s, got %s", xdg, cfgPath)
	}
	if !config.NeedsSetup(false) {
		t.Fatal("expected NeedsSetup=true with no config or env keys")
	}

	err := config.SaveFile(cfgPath, config.FileConfig{
		Provider:               "openai",
		BaseURL:                "https://relay.example/v1",
		APIKey:                 "sk-file-secret",
		Model:                  "custom-model",
		Mode:                   "frontier",
		Effort:                 "high",
		UseRollingCacheControl: true,
	})
	if err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms, got %o", info.Mode().Perm())
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.ConfigExists || cfg.Provider != "openai" || cfg.Model != "custom-model" || cfg.Mode != session.ModeFrontier || cfg.Effort != "high" || cfg.APIKey != "sk-file-secret" || !cfg.UseRollingCacheControl {
		t.Fatalf("unexpected loaded config: %+v", cfg)
	}

	// Env vars override config file.
	t.Setenv("BITMASK_MODEL", "env-model")
	t.Setenv("BITMASK_EFFORT", "low")
	cfg2, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load env override: %v", err)
	}
	if cfg2.Model != "env-model" || cfg2.Effort != "low" || cfg2.Provider != "openai" {
		t.Fatalf("unexpected env-overridden config: %+v", cfg2)
	}

	// Switching BITMASK_PROVIDER must NOT leak the other provider's key, URL, model, or rolling flag.
	t.Setenv("BITMASK_MODEL", "")
	t.Setenv("BITMASK_PROVIDER", "anthropic")
	cfg3, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load switched provider: %v", err)
	}
	if cfg3.Provider != "anthropic" || cfg3.APIKey != "" || cfg3.BaseURL != "" || cfg3.Model != config.DefaultModel("anthropic") || cfg3.UseRollingCacheControl {
		t.Fatalf("provider-specific fields leaked across provider switch: %+v", cfg3)
	}
}

func TestRunSetupFlows(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Run("anthropic saves secret without echoing", func(t *testing.T) {
		t.Setenv("ANTHROPIC_API_KEY", "")
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		in := strings.NewReader("1\n\nsk-ant-super-secret\nclaude-sonnet-4-6\n1\nmedium\n")
		var out bytes.Buffer
		fc, err := config.RunSetup(config.SetupOptions{In: in, Out: &out, ConfigPath: cfgPath})
		if err != nil {
			t.Fatalf("RunSetup: %v", err)
		}
		if fc.Provider != "anthropic" || fc.APIKey != "sk-ant-super-secret" || fc.Model != "claude-sonnet-4-6" || fc.Mode != "guided" || fc.Effort != "medium" {
			t.Fatalf("unexpected config: %+v", fc)
		}
		if strings.Contains(out.String(), "sk-ant-super-secret") {
			t.Fatalf("secret leaked into setup output: %s", out.String())
		}
	})

	t.Run("ollama local needs no key", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		in := strings.NewReader("3\n\n\n2\nhigh\n")
		var out bytes.Buffer
		fc, err := config.RunSetup(config.SetupOptions{In: in, Out: &out, ConfigPath: cfgPath})
		if err != nil {
			t.Fatalf("RunSetup: %v", err)
		}
		if fc.Provider != "openai" || fc.BaseURL != "http://localhost:11434/v1" || fc.APIKey != "" || fc.Model != "qwen2.5-coder" || fc.Mode != "frontier" || fc.Effort != "high" {
			t.Fatalf("unexpected ollama config: %+v", fc)
		}
	})

	t.Run("anthropic relay rolling cache option", func(t *testing.T) {
		t.Setenv("ANTHROPIC_API_KEY", "from-env")
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		in := strings.NewReader("1\nhttps://relay.example\ny\nmy-claude\n1\nlow\n")
		var out bytes.Buffer
		fc, err := config.RunSetup(config.SetupOptions{In: in, Out: &out, ConfigPath: cfgPath})
		if err != nil {
			t.Fatalf("RunSetup: %v", err)
		}
		if fc.APIKeyEnv != "ANTHROPIC_API_KEY" || fc.APIKey != "" || !fc.UseRollingCacheControl || fc.BaseURL != "https://relay.example" {
			t.Fatalf("unexpected relay config: %+v", fc)
		}
	})
}
