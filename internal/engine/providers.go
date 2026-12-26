package engine

import (
	"fmt"
	"os"
	"strings"

	bitmaskauth "github.com/xCaptaiN09/bitmask/internal/auth"
	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
)

// ListProviders enumerates selectable providers with readiness state:
// subscription logins, env/file API keys, and keyless local servers.
func (e *Engine) ListProviders() protocol.ProvidersListResult {
	e.mu.Lock()
	cfg := e.cfg
	e.mu.Unlock()

	store, _ := bitmaskauth.Load()
	fc, fileExists, _ := config.LoadFile(cfg.ConfigPath)

	activeID := ""
	out := make([]protocol.ProviderEntry, 0, len(config.Presets()))
	for _, p := range config.Presets() {
		entry := protocol.ProviderEntry{ID: p.ID, Name: p.Name, Tag: p.Tag, Detail: p.Description}
		switch {
		case p.OAuth:
			if store != nil {
				if c, ok := store.Get(p.Provider); ok {
					entry.Ready = true
					if c.Email != "" {
						entry.Detail = c.Email
					}
				}
			}
			if !entry.Ready {
				entry.Note = "not signed in — /login"
			}
		case p.NoKey:
			entry.Ready = true
			entry.Detail = p.BaseURL
			entry.Note = "local server must be running"
		case p.NeedsURL:
			// Custom relay: ready when the active config already points at one.
			if cfg.Provider == p.Provider && cfg.BaseURL != "" && !matchesOtherPreset(cfg) {
				entry.Ready = true
				entry.Detail = cfg.BaseURL
			} else {
				entry.Note = "needs base URL + key — /setup"
			}
		default:
			if p.EnvVar != "" && strings.TrimSpace(os.Getenv(p.EnvVar)) != "" {
				entry.Ready = true
				entry.Detail = "$" + p.EnvVar
			} else if fileExists && fc.Provider == p.Provider && sameBase(fc.BaseURL, p.BaseURL) && (fc.APIKey != "" || fc.APIKeyEnv != "") {
				entry.Ready = true
				entry.Detail = "saved key"
			}
			if !entry.Ready {
				entry.Note = "no key — /setup or $" + p.EnvVar
			}
		}
		if p.Provider == cfg.Provider && sameBase(p.BaseURL, cfg.BaseURL) && !p.NeedsURL {
			entry.Active = true
			activeID = p.ID
		}
		out = append(out, entry)
	}
	if activeID == "" {
		out = append(out, protocol.ProviderEntry{
			ID: "current", Name: cfg.Provider, Tag: "ACTIVE",
			Detail: cfg.BaseURL, Active: true, Ready: true,
		})
		activeID = "current"
	}
	return protocol.ProvidersListResult{Active: activeID, Providers: out}
}

func sameBase(a, b string) bool {
	return strings.TrimRight(strings.TrimSpace(a), "/") == strings.TrimRight(strings.TrimSpace(b), "/")
}

func matchesOtherPreset(cfg config.Config) bool {
	for _, p := range config.Presets() {
		if !p.NeedsURL && p.Provider == cfg.Provider && sameBase(p.BaseURL, cfg.BaseURL) {
			return true
		}
	}
	return false
}

// SwitchProvider rebuilds the provider client and starts a fresh session.
// session.start pins provider/model, so switching never mutates a live thread.
// The selection is remembered as the default for the next launch.
func (e *Engine) SwitchProvider(id string) (protocol.ProviderSetResult, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	var preset *config.ProviderPreset
	for _, p := range config.Presets() {
		if p.ID == id || p.Provider == id {
			pc := p
			preset = &pc
			break
		}
	}
	if preset == nil {
		return protocol.ProviderSetResult{}, fmt.Errorf("unknown provider %q (try /provider for the list)", id)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.turnActive {
		return protocol.ProviderSetResult{}, fmt.Errorf("cannot switch provider while a turn is active")
	}

	newCfg := e.cfg
	newCfg.Provider = preset.Provider
	newCfg.BaseURL = preset.BaseURL
	newCfg.APIKey = ""
	newCfg.APIKeyEnv = preset.EnvVar
	newCfg.UseRollingCacheControl = false
	model := preset.DefaultModel

	if preset.NeedsURL {
		// Keep the currently configured relay.
		newCfg.BaseURL = e.cfg.BaseURL
		newCfg.APIKey = e.cfg.APIKey
		newCfg.APIKeyEnv = e.cfg.APIKeyEnv
		newCfg.UseRollingCacheControl = e.cfg.UseRollingCacheControl
		model = e.cfg.Model
	} else if fc, exists, _ := config.LoadFile(e.cfg.ConfigPath); exists && fc.Provider == preset.Provider && sameBase(fc.BaseURL, preset.BaseURL) {
		newCfg.APIKey = fc.APIKey
		if fc.APIKeyEnv != "" {
			newCfg.APIKeyEnv = fc.APIKeyEnv
		}
		newCfg.UseRollingCacheControl = fc.UseRollingCacheControl
		if fc.Model != "" {
			model = fc.Model
		}
	}
	if preset.OAuth {
		if s, err := bitmaskauth.Load(); err == nil {
			if _, ok := s.Get(preset.Provider); !ok {
				return protocol.ProviderSetResult{}, fmt.Errorf("%s not signed in — run /login %s", preset.Name, preset.ID)
			}
		}
	}
	// Recall the last explicit model/effort for this provider, if any.
	effort := e.effort
	if !preset.NeedsURL {
		last, _, _ := config.LoadLast(e.cfg.LastPath)
		if m := strings.TrimSpace(last.Models[preset.ID]); m != "" {
			model = m
		}
		if ef := strings.TrimSpace(last.Efforts[preset.ID]); ef != "" {
			if _, err := config.ValidateEffort(ef); err == nil {
				effort = ef
			}
		}
	}
	if model == "" {
		model = config.DefaultModel(preset.Provider)
	}
	newCfg.Model = model
	newCfg.Effort = effort

	prov, err := config.BuildProvider(newCfg)
	if err != nil {
		return protocol.ProviderSetResult{}, err
	}
	e.prov = prov
	e.cfg = newCfg
	e.resetCatalog()

	snap, err := e.startSessionLocked(protocol.SessionStartParams{
		Mode:     e.mode,
		Model:    model,
		Effort:   effort,
		RepoPath: e.repoPath,
	}, "", "")
	if err != nil {
		return protocol.ProviderSetResult{}, err
	}
	e.mu.Unlock()
	e.emit(protocol.NotifyStatus, snap)
	e.rememberLast(func(st *config.LastState) {
		st.Provider = preset.ID
		rememberModel(st, config.PresetIDFor(newCfg), model)
		rememberEffort(st, config.PresetIDFor(newCfg), effort)
	})
	e.mu.Lock()
	return protocol.ProviderSetResult{
		Snapshot: snap,
		Note:     "saved — next launch starts on " + preset.Name,
	}, nil
}

// Login starts an async browser OAuth flow and reports progress via notes.
func (e *Engine) Login(provider string) (protocol.AckResult, error) {
	target := strings.ToLower(strings.TrimSpace(provider))
	switch target {
	case "codex", "chatgpt", "openai":
		target = "codex"
	case "antigravity", "google":
		target = "antigravity"
	default:
		return protocol.AckResult{}, fmt.Errorf("unknown login target %q (expected codex or antigravity)", provider)
	}
	if !e.loginBusy.CompareAndSwap(false, true) {
		return protocol.AckResult{}, fmt.Errorf("a sign-in is already in progress")
	}

	e.mu.Lock()
	sid := e.sessionID
	e.mu.Unlock()

	e.safeGo("login", func() {
		defer e.loginBusy.Store(false)
		opts := bitmaskauth.LoginOptions{
			OpenBrowser: true,
			OnURL: func(u string) {
				e.emit(protocol.NotifyNote, protocol.NoteNotification{
					SessionID: sid,
					Text:      "sign-in: opening browser… if it does not open, visit:\n" + u,
				})
			},
		}
		var cred bitmaskauth.Credential
		var err error
		switch target {
		case "codex":
			cred, err = bitmaskauth.LoginCodexWith(e.closeCtx, opts)
		case "antigravity":
			cred, err = bitmaskauth.LoginAntigravityWith(e.closeCtx, opts)
		}
		if err != nil {
			e.emit(protocol.NotifyNote, protocol.NoteNotification{
				SessionID: sid,
				Text:      "login failed: " + err.Error(),
			})
			return
		}
		who := cred.Email
		if who == "" {
			who = "account"
		}
		e.emit(protocol.NotifyNote, protocol.NoteNotification{
			SessionID: sid,
			Text:      fmt.Sprintf("logged in to %s as %s — /provider to switch", target, who),
		})
	})
	return protocol.AckResult{OK: true}, nil
}