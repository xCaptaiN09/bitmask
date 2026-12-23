package session_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

func TestDefaultSessionsDirRespectsXDG(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/tmp/custom-xdg")
	want := filepath.Join("/tmp/custom-xdg", "bitmask", "sessions")
	if got := session.DefaultSessionsDir(); got != want {
		t.Fatalf("DefaultSessionsDir = %q, want %q", got, want)
	}
}

func TestStoreIndexListRebuildAndLatestForRepo(t *testing.T) {
	dir := t.TempDir()
	store := session.NewStore(dir)
	base := time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)

	makeSession := func(id, repo, prompt string, ts time.Time) {
		clock := func() time.Time {
			cur := ts
			ts = ts.Add(time.Second)
			return cur
		}
		log, path, err := store.CreateSession(id, session.WithClock(clock))
		if err != nil {
			t.Fatalf("CreateSession %s: %v", id, err)
		}
		if _, err := log.Append(session.Event{
			Type: session.EventSessionStart,
			SessionStart: &session.SessionStartPayload{
				SessionID: id,
				RepoPath:  repo,
				Mode:      session.ModeGuided,
				Provider:  "anthropic",
				Model:     "claude-sonnet-5-5",
				System:    []session.TextBlock{{Type: session.BlockText, Text: "sys"}},
				Tools:     []session.ToolDef{},
			},
		}); err != nil {
			t.Fatalf("append start: %v", err)
		}
		if _, err := log.Append(session.Event{
			Type:        session.EventUserMessage,
			UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: prompt}}},
		}); err != nil {
			t.Fatalf("append user: %v", err)
		}
		if _, err := log.Append(session.Event{
			Type:  session.EventUsage,
			Usage: &session.UsagePayload{Turn: 1, Model: "claude-sonnet-5-5", InputTokens: 100, OutputTokens: 20, CacheReadTokens: 400, CostUSD: 0.002},
		}); err != nil {
			t.Fatalf("append usage: %v", err)
		}
		_ = log.Close()
		if err := store.UpdateIndex(session.MetaFromEvents(path, func() []session.Event {
			f, _ := os.Open(path)
			defer func() { _ = f.Close() }()
			evs, _ := session.ReadEvents(f)
			return evs
		}())); err != nil {
			t.Fatalf("UpdateIndex %s: %v", id, err)
		}
	}

	makeSession("s1", "/repo/a", "first task in repo a", base)
	makeSession("s2", "/repo/b", "task in repo b", base.Add(10*time.Second))
	makeSession("s3", "/repo/a", strings.Repeat("long ", 30), base.Add(20*time.Second))

	repoA, err := store.List("/repo/a")
	if err != nil {
		t.Fatalf("List repoA: %v", err)
	}
	if len(repoA) != 2 || repoA[0].SessionID != "s3" || repoA[1].SessionID != "s1" {
		t.Fatalf("unexpected repoA list: %+v", repoA)
	}
	if !strings.HasSuffix(repoA[0].Title, "...") || len([]rune(repoA[0].Title)) > 80 {
		t.Fatalf("title not truncated: %q", repoA[0].Title)
	}
	if repoA[0].LastPromptTokens != 500 || repoA[0].Turns != 1 {
		t.Fatalf("unexpected usage rollup in meta: %+v", repoA[0])
	}

	latest, ok, err := store.LatestForRepo("/repo/a")
	if err != nil || !ok || latest.SessionID != "s3" {
		t.Fatalf("LatestForRepo = %+v ok=%v err=%v", latest, ok, err)
	}

	// Corrupt index.json and confirm automatic rebuild from NDJSON logs.
	if err := os.WriteFile(filepath.Join(dir, "index.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatalf("corrupt index: %v", err)
	}
	rebuilt, err := store.List("")
	if err != nil || len(rebuilt) != 3 {
		t.Fatalf("expected rebuilt index with 3 sessions, got %d err=%v", len(rebuilt), err)
	}
}
