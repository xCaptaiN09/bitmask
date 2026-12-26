package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// LastState remembers the most recent explicit selections (provider, model,
// effort, mode, permissions, sandbox, thinking) so the next launch starts where
// the user left off. It is a recall layer, not the /setup defaults: config.json
// keeps the wizard-chosen baseline; last.json overlays it at load time.
// Models/Efforts are keyed by preset ID so switching providers never leaks a
// model or effort from another provider's plan.
type LastState struct {
	Provider    string            `json:"provider,omitempty"` // preset ID, e.g. "codex", "openrouter"
	Models      map[string]string `json:"models,omitempty"`   // preset ID -> model
	Efforts     map[string]string `json:"efforts,omitempty"`  // preset ID -> effort
	Mode        string            `json:"mode,omitempty"`
	Permissions string            `json:"permissions,omitempty"`
	Sandbox     string            `json:"sandbox,omitempty"`
	Thinking    *bool             `json:"thinking,omitempty"`
}

// DefaultLastPath returns $XDG_STATE_HOME/bitmask/last.json or
// ~/.local/state/bitmask/last.json.
func DefaultLastPath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); xdg != "" {
		return filepath.Join(xdg, "bitmask", "last.json")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "state", "bitmask", "last.json")
	}
	return filepath.Join(os.TempDir(), "bitmask", "last.json")
}

// LoadLast reads LastState from path. Returns (zero, false, nil) when missing.
func LoadLast(path string) (LastState, bool, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultLastPath()
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return LastState{}, false, nil
	}
	if err != nil {
		return LastState{}, false, fmt.Errorf("read last state %s: %w", path, err)
	}
	var st LastState
	if err := json.Unmarshal(raw, &st); err != nil {
		return LastState{}, true, fmt.Errorf("parse last state %s: %w", path, err)
	}
	return st, true, nil
}

// SaveLast atomically writes LastState with 0600 permissions.
func SaveLast(path string, st LastState) error {
	if strings.TrimSpace(path) == "" {
		path = DefaultLastPath()
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(st); err != nil {
		return fmt.Errorf("encode last state: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".last-tmp-*")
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

var lastMu sync.Mutex

// Remember read-modify-writes the last-used state. mutate runs under a
// process-wide lock so concurrent engines cannot clobber each other's fields.
// A corrupt or unreadable existing file is treated as empty (self-healing).
func Remember(path string, mutate func(*LastState)) error {
	if strings.TrimSpace(path) == "" || mutate == nil {
		return nil
	}
	lastMu.Lock()
	defer lastMu.Unlock()
	st, _, err := LoadLast(path)
	if err != nil {
		st = LastState{}
	}
	mutate(&st)
	return SaveLast(path, st)
}

// RememberSelection records provider/model/effort/mode in one write. Empty
// fields are left untouched. Used by setup wizards and explicit CLI flags.
func RememberSelection(path, presetID, model, effort, mode string) error {
	return Remember(path, func(st *LastState) {
		if presetID != "" {
			st.Provider = presetID
		}
		if model != "" {
			if st.Models == nil {
				st.Models = map[string]string{}
			}
			st.Models[presetID] = model
		}
		if effort != "" {
			if st.Efforts == nil {
				st.Efforts = map[string]string{}
			}
			st.Efforts[presetID] = effort
		}
		if mode != "" {
			st.Mode = mode
		}
	})
}

// PresetByID resolves a preset by its ID first, then by provider family name.
func PresetByID(id string) *ProviderPreset {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return nil
	}
	for _, p := range Presets() {
		if p.ID == id {
			pc := p
			return &pc
		}
	}
	for _, p := range Presets() {
		if p.Provider == id && !p.NeedsURL {
			pc := p
			return &pc
		}
	}
	return nil
}

// PresetIDFor returns the preset ID matching cfg's provider family and base
// URL. The five first-party families use their provider name (their presets
// carry no base URL); unknown endpoints get a provider@base key so a custom
// relay's model memory never leaks into the direct provider's.
func PresetIDFor(cfg Config) string {
	prov := strings.ToLower(strings.TrimSpace(cfg.Provider))
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	for _, p := range Presets() {
		if p.Provider == prov && !p.NeedsURL && strings.TrimRight(p.BaseURL, "/") == base {
			return p.ID
		}
	}
	if base != "" {
		return prov + "@" + base
	}
	return prov
}
