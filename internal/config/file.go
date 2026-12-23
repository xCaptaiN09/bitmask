package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FileConfig is the persisted user config stored at $XDG_CONFIG_HOME/bitmask/config.json.
type FileConfig struct {
	Provider               string `json:"provider,omitempty"`
	BaseURL                string `json:"base_url,omitempty"`
	APIKey                 string `json:"api_key,omitempty"`
	APIKeyEnv              string `json:"api_key_env,omitempty"`
	Model                  string `json:"model,omitempty"`
	Mode                   string `json:"mode,omitempty"`
	Effort                 string `json:"effort,omitempty"`
	UseRollingCacheControl bool   `json:"rolling_cache,omitempty"`
	Checkpoints            *bool  `json:"checkpoints,omitempty"`
	Sandbox                string `json:"sandbox,omitempty"`
	Redact                 *bool  `json:"redact,omitempty"`
	VerifyCommand          string `json:"verify_command,omitempty"`
	Diagnostics            string `json:"diagnostics,omitempty"`
	Keepalive              bool   `json:"keepalive,omitempty"`
	Accent                 string `json:"accent,omitempty"`
}

// DefaultConfigPath returns $XDG_CONFIG_HOME/bitmask/config.json or ~/.config/bitmask/config.json.
func DefaultConfigPath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "bitmask", "config.json")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "bitmask", "config.json")
	}
	return filepath.Join(os.TempDir(), "bitmask", "config.json")
}

// LoadFile reads FileConfig from path. Returns (zero, false, nil) when missing.
func LoadFile(path string) (FileConfig, bool, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultConfigPath()
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return FileConfig{}, false, nil
	}
	if err != nil {
		return FileConfig{}, false, fmt.Errorf("read config %s: %w", path, err)
	}
	var fc FileConfig
	if err := json.Unmarshal(raw, &fc); err != nil {
		return FileConfig{}, true, fmt.Errorf("parse config %s: %w", path, err)
	}
	return fc, true, nil
}

// SaveFile atomically writes FileConfig with 0600 permissions.
func SaveFile(path string, fc FileConfig) error {
	if strings.TrimSpace(path) == "" {
		path = DefaultConfigPath()
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(fc); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".config-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
