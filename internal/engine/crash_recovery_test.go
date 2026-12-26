package engine_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// panicOnceProvider panics on the first Stream call (simulating an adapter
// bug like the PDF crash) and behaves normally afterwards.
type panicOnceProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *panicOnceProvider) Name() string { return "gemini" }
func (p *panicOnceProvider) Capabilities(model string) provider.ModelCaps {
	return provider.LookupModelCaps("gemini", model)
}
func (p *panicOnceProvider) Stream(ctx context.Context, req provider.StreamRequest, onEvent func(provider.StreamEvent) error) (provider.StreamResult, error) {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.mu.Unlock()
	if n == 1 {
		panic("simulated adapter panic on document block")
	}
	return provider.StreamResult{
		Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "recovered and answered"}},
		Usage:  provider.Usage{InputTokens: 10, OutputTokens: 3},
		Model:  "gemini-3-flash",
	}, nil
}

// TestTurnPanicIsRecoveredAndLogged verifies a panic in the turn pipeline is
// converted into a turn error + crash report, the engine stays usable, and a
// crash note with the log path is surfaced.
func TestTurnPanicIsRecoveredAndLogged(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateDir)

	cfg := config.Config{
		Provider: "gemini", Model: "gemini-3-flash", Mode: session.ModeGuided,
		WorkDir: t.TempDir(), SessionsDir: filepath.Join(t.TempDir(), "sessions"),
		AutoApprove: true,
	}
	client, _, notifs, cleanup := startPipeHarness(t, cfg, &panicOnceProvider{})
	defer cleanup()

	if _, err := client.StartSession(context.Background(), protocol.SessionStartParams{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.SubmitTurn(context.Background(), "can you see this"); err != nil {
		t.Fatal(err)
	}

	var td protocol.TurnDoneNotification
	var crashNote string
	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-notifs:
			switch msg.Method {
			case protocol.NotifyNote:
				var n protocol.NoteNotification
				if json.Unmarshal(msg.Params, &n) == nil && strings.Contains(n.Text, "crash log saved") {
					crashNote = n.Text
				}
			case protocol.NotifyTurnDone:
				if json.Unmarshal(msg.Params, &td) != nil {
					t.Fatal("decode turn_done")
				}
				goto done
			}
		case <-deadline:
			t.Fatal("timed out waiting for turn_done after panic")
		}
	}
done:
	if !strings.Contains(td.Error, "internal crash") {
		t.Fatalf("expected recovered crash error, got %q", td.Error)
	}
	if crashNote == "" {
		t.Fatalf("expected a crash note with log path")
	}
	// Extract path from the note and verify the report exists with the reason.
	idx := strings.Index(crashNote, "crash log saved: ")
	path := strings.TrimSpace(crashNote[idx+len("crash log saved: "):])
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("crash report missing at %s: %v", path, err)
	}
	if !strings.Contains(string(raw), "simulated adapter panic") {
		t.Fatalf("crash report must contain the panic reason:\n%s", raw)
	}
	if !strings.Contains(filepath.Dir(path), filepath.Join(stateDir, "bitmask", "crashes")) {
		t.Fatalf("crash report must live under XDG state crashes dir, got %s", path)
	}

	// Engine must remain usable: snapshot works (mutex released) and a second
	// turn completes normally.
	if _, err := client.GetCost(context.Background()); err != nil {
		t.Fatalf("engine must stay usable after a recovered panic: %v", err)
	}
	if _, err := client.SubmitTurn(context.Background(), "try again"); err != nil {
		t.Fatal(err)
	}
	td2, _ := waitTurnDone(t, notifs, nil)
	if td2.Error != "" {
		t.Fatalf("second turn must succeed, got %q", td2.Error)
	}
}