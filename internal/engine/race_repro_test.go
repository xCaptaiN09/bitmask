package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// TestConcurrentReadsDuringLargeStreamingTurn reproduces the heap-corruption
// crash seen when a PDF/image reply streams while the UI polls status/trace/ps.
// Run with -race. The turn goroutine renders+streams large blocks while the
// server dispatch goroutine services concurrent read RPCs.
func TestConcurrentReadsDuringLargeStreamingTurn(t *testing.T) {
	cfg := config.Config{
		Provider:    "gemini",
		Mode:        session.ModeGuided,
		Model:       "gemini-3-flash",
		Effort:      "medium",
		SessionsDir: t.TempDir(),
		WorkDir:     t.TempDir(),
		AutoApprove: true,
	}
	big := strings.Repeat("A", 60*1024) // ~60KB, like an echoed PDF/image payload
	prov := &fakeProvider{
		name: "gemini",
		fn: func(ctx context.Context, call int, req provider.StreamRequest, onEvent func(provider.StreamEvent) error) (provider.StreamResult, error) {
			// Stream the large payload in chunks with tiny pauses to widen the
			// window where concurrent readers touch shared engine state.
			for i := 0; i < len(big); i += 4096 {
				end := i + 4096
				if end > len(big) {
					end = len(big)
				}
				if err := onEvent(provider.StreamEvent{Type: provider.EventTextDelta, Text: big[i:end]}); err != nil {
					return provider.StreamResult{}, err
				}
				time.Sleep(200 * time.Microsecond)
			}
			if call == 1 {
				return provider.StreamResult{
					Model: "gemini-3-flash",
					Blocks: []session.ContentBlock{
						{Type: session.BlockText, Text: big},
						{Type: session.BlockToolUse, ID: "b1", Name: "bash", Input: json.RawMessage(`{"command":"echo ok"}`)},
					},
					Usage: provider.Usage{InputTokens: 15000, OutputTokens: 15000, CostUSD: 0.001},
				}, nil
			}
			return provider.StreamResult{
				Model:  "gemini-3-flash",
				Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "done"}},
				Usage:  provider.Usage{InputTokens: 16000, OutputTokens: 5, CostUSD: 0.001},
			}, nil
		},
	}

	client, _, notifs, cleanup := startPipeHarness(t, cfg, prov)
	defer cleanup()
	ctx := context.Background()
	if _, err := client.StartSession(ctx, protocol.SessionStartParams{
		Mode: session.ModeGuided, Model: "gemini-3-flash", Effort: "medium", RepoPath: cfg.WorkDir,
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	if _, err := client.SubmitTurn(ctx, "can u see this"); err != nil {
		t.Fatalf("submit: %v", err)
	}

	// Hammer read RPCs concurrently while the turn streams. These execute on
	// the server dispatch goroutine, racing the turn goroutine.
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, _ = client.Status(ctx)
				_, _ = client.GetCost(ctx)
				_, _ = client.Trace(ctx)
				_, _ = client.Ps(ctx, "")
				_, _ = client.Diff(ctx, "")
				_, _ = client.ListApprovals(ctx)
				_, _ = client.ListCheckpoints(ctx)
			}
		}()
	}

	deadline := time.After(15 * time.Second)
	for {
		select {
		case msg := <-notifs:
			if msg.Method == protocol.NotifyTurnDone {
				close(stop)
				wg.Wait()
				return
			}
		case <-deadline:
			close(stop)
			wg.Wait()
			t.Fatal("turn did not complete")
		}
	}
}
