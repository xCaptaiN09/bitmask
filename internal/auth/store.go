// Package auth stores OAuth credentials and runs browser login flows.
// Credentials live at $XDG_DATA_HOME/bitmask/auth.json with 0600 permissions.
package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Credential is one stored provider login.
type Credential struct {
	Type         string `json:"type"` // "oauth"
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	IDToken      string `json:"id_token,omitempty"`
	Expiry       int64  `json:"expiry,omitempty"` // unix seconds
	AccountID    string `json:"account_id,omitempty"`
	ProjectID    string `json:"project_id,omitempty"`
	Email        string `json:"email,omitempty"`
}

// Store is the on-disk credential file.
type Store struct {
	Providers map[string]Credential `json:"providers"`
}

var storeMu sync.Mutex

// DefaultPath returns $XDG_DATA_HOME/bitmask/auth.json or ~/.local/share/bitmask/auth.json.
func DefaultPath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "bitmask", "auth.json")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "share", "bitmask", "auth.json")
	}
	return filepath.Join(os.TempDir(), "bitmask", "auth.json")
}

// Load reads the credential store; a missing file yields an empty store.
func Load() (*Store, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	return loadLocked()
}

func loadLocked() (*Store, error) {
	raw, err := os.ReadFile(DefaultPath())
	if errors.Is(err, os.ErrNotExist) {
		return &Store{Providers: map[string]Credential{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var s Store
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("parse auth store: %w", err)
	}
	if s.Providers == nil {
		s.Providers = map[string]Credential{}
	}
	return &s, nil
}

// Get returns the credential for provider, if present.
func (s *Store) Get(provider string) (Credential, bool) {
	c, ok := s.Providers[provider]
	return c, ok
}

// Save writes the credential for provider atomically with 0600 permissions.
func Save(provider string, c Credential) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	s, err := loadLocked()
	if err != nil {
		return err
	}
	s.Providers[provider] = c
	return writeLocked(s)
}

// Delete removes a provider credential.
func Delete(provider string) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	s, err := loadLocked()
	if err != nil {
		return err
	}
	delete(s.Providers, provider)
	return writeLocked(s)
}

func writeLocked(s *Store) error {
	path := DefaultPath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".auth-tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(name)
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
	if err := os.Rename(name, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// Valid reports whether the access token is present and not near expiry.
func (c Credential) Valid() bool {
	if c.AccessToken == "" {
		return false
	}
	if c.Expiry == 0 {
		return true
	}
	return time.Now().Unix() < c.Expiry-60
}