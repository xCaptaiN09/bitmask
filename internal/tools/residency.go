package tools

import (
	"path/filepath"
	"strings"
	"sync"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

// ReadRecord tracks one unspilled read currently resident in active context.
type ReadRecord struct {
	Path   string
	SHA256 string
	Range  string
	Lines  int
}

// Residency tracks which (path, sha256, range) slices are resident in the
// active session context so read can emit compact dedup stubs safely.
type Residency struct {
	mu      sync.Mutex
	entries map[string]ReadRecord
}

// NewResidency creates an empty residency tracker.
func NewResidency() *Residency {
	return &Residency{entries: make(map[string]ReadRecord)}
}

// Lookup returns the cached read record only if both path+range and live SHA-256 match.
func (r *Residency) Lookup(path, sha256, rangeKey string) (ReadRecord, bool) {
	key := residencyKey(path, rangeKey)
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, ok := r.entries[key]
	if !ok || rec.SHA256 != sha256 {
		return ReadRecord{}, false
	}
	return rec, true
}

// Record marks an unspilled read slice as resident in active context.
func (r *Residency) Record(path, sha256, rangeKey string, lines int) {
	norm := filepath.Clean(path)
	key := residencyKey(norm, rangeKey)
	r.mu.Lock()
	r.entries[key] = ReadRecord{
		Path:   norm,
		SHA256: sha256,
		Range:  rangeKey,
		Lines:  lines,
	}
	r.mu.Unlock()
}

// Invalidate drops all resident range records for path.
func (r *Residency) Invalidate(path string) {
	prefix := filepath.Clean(path) + "\x00"
	r.mu.Lock()
	for k := range r.entries {
		if strings.HasPrefix(k, prefix) {
			delete(r.entries, k)
		}
	}
	r.mu.Unlock()
}

// SeedFromEvents rebuilds residency state when resuming a session log.
func (r *Residency) SeedFromEvents(events []session.Event) {
	r.mu.Lock()
	clear(r.entries)
	r.mu.Unlock()

	for _, ev := range events {
		if ev.Type != session.EventToolResult || ev.ToolResult == nil || ev.ToolResult.Meta == nil {
			continue
		}
		m := ev.ToolResult.Meta
		switch ev.ToolResult.ToolName {
		case "read":
			if !ev.ToolResult.IsError && !m.Deduped && m.SpillPath == "" && m.Path != "" && m.SHA256 != "" && m.Range != "" {
				lineCount := strings.Count(ev.ToolResult.Content, "\n")
				if ev.ToolResult.Content != "" && !strings.HasSuffix(ev.ToolResult.Content, "\n") {
					lineCount++
				}
				r.Record(m.Path, m.SHA256, m.Range, lineCount)
			}
		case "edit", "write":
			if !ev.ToolResult.IsError && m.Path != "" {
				r.Invalidate(m.Path)
			}
		}
	}
}

func residencyKey(path, rangeKey string) string {
	return filepath.Clean(path) + "\x00" + rangeKey
}
