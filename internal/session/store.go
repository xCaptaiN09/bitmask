package session

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	indexFileName = "index.json"
	maxTitleRunes = 80
)

// SessionMeta stores lightweight listing metadata for one saved session log.
type SessionMeta struct {
	SessionID        string  `json:"session_id"`
	RepoPath         string  `json:"repo_path,omitempty"`
	Title            string  `json:"title,omitempty"`
	Mode             Mode    `json:"mode"`
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	CreatedAt        string  `json:"created_at"`
	UpdatedAt        string  `json:"updated_at"`
	EventCount       int     `json:"event_count"`
	Turns            int     `json:"turns"`
	LastPromptTokens int     `json:"last_prompt_tokens,omitempty"`
	CostUSD          float64 `json:"cost_usd,omitempty"`
	ParentSessionID  string  `json:"parent_session_id,omitempty"`
	FilePath         string  `json:"file_path"`
}

type sessionIndex struct {
	Sessions []SessionMeta `json:"sessions"`
}

// DefaultSessionsDir returns $XDG_DATA_HOME/bitmask/sessions or ~/.local/share/bitmask/sessions.
func DefaultSessionsDir() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "bitmask", "sessions")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "share", "bitmask", "sessions")
	}
	return filepath.Join(os.TempDir(), "bitmask", "sessions")
}

// NewSessionID generates a sortable, collision-resistant session identifier.
func NewSessionID(now time.Time) string {
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	return fmt.Sprintf("%s-%s", now.UTC().Format("20060102T150405Z"), hex.EncodeToString(rnd[:]))
}

// Store manages NDJSON session logs and their rebuildable index.json metadata cache.
type Store struct {
	mu  sync.Mutex
	dir string
}

// NewStore returns a Store rooted at dir (defaults to DefaultSessionsDir).
func NewStore(dir string) *Store {
	if strings.TrimSpace(dir) == "" {
		dir = DefaultSessionsDir()
	}
	return &Store{dir: filepath.Clean(dir)}
}

// Dir returns the store root directory.
func (s *Store) Dir() string {
	return s.dir
}

// PathFor maps a session ID to its NDJSON log path safely inside the store dir.
func (s *Store) PathFor(sessionID string) string {
	safe := sanitizeSessionID(sessionID)
	if safe == "" {
		safe = "session"
	}
	return filepath.Join(s.dir, safe+".ndjson")
}

// CreateSession opens a new session log file inside the store directory.
func (s *Store) CreateSession(sessionID string, opts ...LogOption) (*Log, string, error) {
	if strings.TrimSpace(sessionID) == "" {
		sessionID = NewSessionID(time.Now().UTC())
	}
	path := s.PathFor(sessionID)
	log, err := OpenLog(path, opts...)
	if err != nil {
		return nil, "", err
	}
	return log, path, nil
}

// OpenSession opens an existing session log and verifies its SHA-256 chain.
func (s *Store) OpenSession(sessionID string, opts ...LogOption) (*Log, string, error) {
	path := s.PathFor(sessionID)
	if _, err := os.Stat(path); err != nil {
		return nil, "", fmt.Errorf("session %q: %w", sessionID, err)
	}
	log, err := OpenLog(path, opts...)
	if err != nil {
		return nil, "", err
	}
	return log, path, nil
}

// UpdateIndex upserts metadata for one session into index.json atomically.
func (s *Store) UpdateIndex(meta SessionMeta) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if meta.SessionID == "" {
		return errors.New("session metadata missing session_id")
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	idx, err := s.readIndexLocked()
	if err != nil {
		idx = sessionIndex{}
	}

	replaced := false
	for i := range idx.Sessions {
		if idx.Sessions[i].SessionID == meta.SessionID {
			idx.Sessions[i] = meta
			replaced = true
			break
		}
	}
	if !replaced {
		idx.Sessions = append(idx.Sessions, meta)
	}
	sortSessions(idx.Sessions)
	return s.writeIndexLocked(idx)
}

// List returns saved sessions sorted newest-first, filtered by repoPath when non-empty.
// If index.json is missing or corrupt, it rebuilds from NDJSON files on disk.
func (s *Store) List(repoPath string) ([]SessionMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx, err := s.readIndexLocked()
	if err != nil {
		idx, err = s.rebuildIndexLocked()
		if err != nil {
			return nil, err
		}
	}

	filterRepo := cleanRepoPath(repoPath)
	out := make([]SessionMeta, 0, len(idx.Sessions))
	for _, m := range idx.Sessions {
		if filterRepo != "" && cleanRepoPath(m.RepoPath) != filterRepo {
			continue
		}
		out = append(out, m)
	}
	sortSessions(out)
	return out, nil
}

// RebuildIndex rescans all *.ndjson logs in the store directory and rewrites index.json.
func (s *Store) RebuildIndex() ([]SessionMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, err := s.rebuildIndexLocked()
	if err != nil {
		return nil, err
	}
	return idx.Sessions, nil
}

// LatestForRepo returns the most recently updated session matching repoPath.
func (s *Store) LatestForRepo(repoPath string) (SessionMeta, bool, error) {
	list, err := s.List(repoPath)
	if err != nil {
		return SessionMeta{}, false, err
	}
	if len(list) == 0 {
		return SessionMeta{}, false, nil
	}
	return list[0], true, nil
}

// MetaFromEvents derives SessionMeta purely from an append-only event slice.
func MetaFromEvents(filePath string, events []Event) SessionMeta {
	var meta SessionMeta
	meta.FilePath = filePath
	meta.EventCount = len(events)
	if len(events) == 0 {
		return meta
	}

	if events[0].Type == EventSessionStart && events[0].SessionStart != nil {
		st := events[0].SessionStart
		meta.SessionID = st.SessionID
		meta.RepoPath = st.RepoPath
		meta.Mode = st.Mode
		meta.Provider = st.Provider
		meta.Model = st.Model
		meta.ParentSessionID = st.ParentSessionID
		meta.CreatedAt = events[0].TS
		meta.UpdatedAt = events[0].TS
	}

	for _, ev := range events {
		if ev.TS != "" {
			meta.UpdatedAt = ev.TS
		}
		if meta.Title == "" && ev.Type == EventUserMessage && ev.UserMessage != nil {
			for _, b := range ev.UserMessage.Blocks {
				if b.Type == BlockText && strings.TrimSpace(b.Text) != "" {
					meta.Title = truncateTitle(b.Text)
					break
				}
			}
		}
		if ev.Type == EventUsage && ev.Usage != nil {
			meta.LastPromptTokens = ev.Usage.InputTokens + ev.Usage.CacheReadTokens + ev.Usage.CacheWriteTokens
		}
	}

	summary := SummarizeUsage(events)
	meta.Turns = summary.Turns
	meta.CostUSD = summary.CostUSD
	return meta
}

func (s *Store) readIndexLocked() (sessionIndex, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, indexFileName))
	if err != nil {
		return sessionIndex{}, err
	}
	var idx sessionIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		return sessionIndex{}, err
	}
	return idx, nil
}

func (s *Store) rebuildIndexLocked() (sessionIndex, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return sessionIndex{Sessions: []SessionMeta{}}, nil
	}
	if err != nil {
		return sessionIndex{}, err
	}

	idx := sessionIndex{Sessions: []SessionMeta{}}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".ndjson") {
			continue
		}
		path := filepath.Join(s.dir, entry.Name())
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		events, rerr := ReadEvents(f)
		_ = f.Close()
		if rerr != nil || len(events) == 0 || events[0].Type != EventSessionStart {
			continue
		}
		meta := MetaFromEvents(path, events)
		if meta.SessionID != "" {
			idx.Sessions = append(idx.Sessions, meta)
		}
	}
	sortSessions(idx.Sessions)
	if err := os.MkdirAll(s.dir, 0o755); err == nil {
		_ = s.writeIndexLocked(idx)
	}
	return idx, nil
}

func (s *Store) writeIndexLocked(idx sessionIndex) error {
	if idx.Sessions == nil {
		idx.Sessions = []SessionMeta{}
	}
	raw, err := marshalCanonicalJSON(idx)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(s.dir, ".index-tmp-*")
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
	if _, err := tmp.Write(raw); err != nil {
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
	if err := os.Rename(tmpName, filepath.Join(s.dir, indexFileName)); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func sortSessions(list []SessionMeta) {
	slices.SortFunc(list, func(a, b SessionMeta) int {
		if c := strings.Compare(b.UpdatedAt, a.UpdatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.SessionID, a.SessionID)
	})
}

func cleanRepoPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(p)
}

func sanitizeSessionID(id string) string {
	var b strings.Builder
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), ".")
}

func truncateTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) <= maxTitleRunes {
		return s
	}
	return string(runes[:maxTitleRunes-3]) + "..."
}
