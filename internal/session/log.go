package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// PreAppendHook runs before validation, hashing, and appending an event.
// Tier 2 secret redaction plugs in here so stored logs and hash chains stay consistent.
type PreAppendHook func(Event) (Event, error)

// LogOption configures a Log instance.
type LogOption func(*Log)

// WithPreAppendHook installs a pre-append sanitizer hook.
func WithPreAppendHook(hook PreAppendHook) LogOption {
	return func(l *Log) {
		l.preAppend = hook
	}
}

// WithClock overrides the UTC timestamp generator for deterministic tests.
func WithClock(clock func() time.Time) LogOption {
	return func(l *Log) {
		if clock != nil {
			l.clock = clock
		}
	}
}

// Log is an append-only, hash-chained NDJSON session log.
type Log struct {
	mu        sync.Mutex
	file      *os.File
	events    []Event
	preAppend PreAppendHook
	clock     func() time.Time
}

// OpenLog opens or creates an NDJSON session log, verifies any existing chain,
// and prepares for append-only writes.
func OpenLog(path string, opts ...LogOption) (*Log, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create session dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open session log: %w", err)
	}

	events, err := ReadEvents(f)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("read session log %s: %w", path, err)
	}
	if err := VerifyChain(events); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("verify session log %s: %w", path, err)
	}

	l := &Log{
		file:   f,
		events: events,
		clock:  func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(l)
		}
	}
	return l, nil
}

// NewMemoryLog creates an in-memory session log for tests and ephemeral runs.
func NewMemoryLog(opts ...LogOption) *Log {
	l := &Log{
		clock: func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(l)
		}
	}
	return l
}

// ReadEvents reads NDJSON events from r without a 64KB line limit.
func ReadEvents(r io.Reader) ([]Event, error) {
	br := bufio.NewReader(r)
	var events []Event
	lineNum := 0

	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			lineNum++
			trimmed := bytes.TrimRight(line, "\r\n")
			if len(trimmed) == 0 {
				return nil, fmt.Errorf("line %d: unexpected blank line", lineNum)
			}
			var ev Event
			if uerr := json.Unmarshal(trimmed, &ev); uerr != nil {
				return nil, fmt.Errorf("line %d: decode event: %w", lineNum, uerr)
			}
			events = append(events, ev)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: read: %w", lineNum+1, err)
		}
	}
	return events, nil
}

// VerifyChain validates sequential numbering, previous-hash links, payload
// invariants, and each event's SHA-256 digest.
func VerifyChain(events []Event) error {
	prevHash := ""
	for i, ev := range events {
		wantSeq := int64(i + 1)
		if ev.Seq != wantSeq {
			return fmt.Errorf("event %d: expected seq %d, got %d", i+1, wantSeq, ev.Seq)
		}
		if ev.PrevHash != prevHash {
			return fmt.Errorf("seq %d: prev_hash mismatch: expected %q, got %q", ev.Seq, prevHash, ev.PrevHash)
		}
		if i == 0 && ev.Type != EventSessionStart {
			return fmt.Errorf("seq 1: first event must be %q, got %q", EventSessionStart, ev.Type)
		}
		if i > 0 && ev.Type == EventSessionStart {
			return fmt.Errorf("seq %d: duplicate %q event", ev.Seq, EventSessionStart)
		}
		if err := ValidateEvent(ev); err != nil {
			return fmt.Errorf("seq %d: %w", ev.Seq, err)
		}
		wantHash, err := ComputeEventHash(ev)
		if err != nil {
			return fmt.Errorf("seq %d: compute hash: %w", ev.Seq, err)
		}
		if ev.Hash != wantHash {
			return fmt.Errorf("seq %d: hash mismatch: expected %s, got %s", ev.Seq, wantHash, ev.Hash)
		}
		prevHash = ev.Hash
	}
	return nil
}

// Append validates, hashes, persists, and records one new event.
func (l *Log) Append(ev Event) (Event, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.preAppend != nil {
		hooked, err := l.preAppend(ev)
		if err != nil {
			return Event{}, fmt.Errorf("pre-append hook: %w", err)
		}
		ev = hooked
	}

	if len(l.events) == 0 && ev.Type != EventSessionStart {
		return Event{}, fmt.Errorf("first event must be %q, got %q", EventSessionStart, ev.Type)
	}
	if len(l.events) > 0 && ev.Type == EventSessionStart {
		return Event{}, fmt.Errorf("duplicate %q event", EventSessionStart)
	}

	ev, err := normalizeEvent(ev)
	if err != nil {
		return Event{}, err
	}
	if err := ValidateEvent(ev); err != nil {
		return Event{}, err
	}

	ev.Seq = int64(len(l.events) + 1)
	if len(l.events) > 0 {
		ev.PrevHash = l.events[len(l.events)-1].Hash
	} else {
		ev.PrevHash = ""
	}
	if ev.TS == "" {
		ev.TS = l.clock().UTC().Format(time.RFC3339Nano)
	}

	hash, err := ComputeEventHash(ev)
	if err != nil {
		return Event{}, fmt.Errorf("compute event hash: %w", err)
	}
	ev.Hash = hash

	if l.file != nil {
		line, err := marshalCanonicalJSON(ev)
		if err != nil {
			return Event{}, fmt.Errorf("marshal event: %w", err)
		}
		line = append(line, '\n')
		if _, err := l.file.Write(line); err != nil {
			return Event{}, fmt.Errorf("write event: %w", err)
		}
		if err := l.file.Sync(); err != nil {
			return Event{}, fmt.Errorf("sync session log: %w", err)
		}
	}

	l.events = append(l.events, ev)
	return ev, nil
}

// Events returns a copy of the event slice. Callers must treat returned event
// pointers as immutable snapshots.
func (l *Log) Events() []Event {
	l.mu.Lock()
	defer l.mu.Unlock()

	out := make([]Event, len(l.events))
	copy(out, l.events)
	return out
}

// Len returns the number of appended events.
func (l *Log) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.events)
}

// Close closes the underlying file, if any.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}
