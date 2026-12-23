package engine_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/engine"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

type fakeProvider struct {
	name  string
	mu    sync.Mutex
	calls int
	fn    func(ctx context.Context, call int, req provider.StreamRequest, onEvent func(provider.StreamEvent) error) (provider.StreamResult, error)
}

func (f *fakeProvider) Name() string { return f.name }

func (f *fakeProvider) Capabilities(model string) provider.ModelCaps {
	return provider.LookupModelCaps(f.name, model)
}

func (f *fakeProvider) Stream(ctx context.Context, req provider.StreamRequest, onEvent func(provider.StreamEvent) error) (provider.StreamResult, error) {
	f.mu.Lock()
	f.calls++
	n := f.calls
	f.mu.Unlock()
	return f.fn(ctx, n, req, onEvent)
}

func startPipeHarness(t *testing.T, cfg config.Config, prov provider.Provider) (client *engine.Client, store *session.Store, notifs chan protocol.Message, cleanup func()) {
	t.Helper()
	store = session.NewStore(cfg.SessionsDir)
	eng, err := engine.New(engine.Options{
		Config:   cfg,
		Store:    store,
		Provider: prov,
		Clock: func() time.Time {
			return time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)
		},
	})
	if err != nil {
		t.Fatalf("engine.New: %v", err)
	}

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		_ = engine.NewServer(eng).Serve(context.Background(), c2sR, s2cW)
		_ = s2cW.Close()
	}()

	notifs = make(chan protocol.Message, 128)
	var clientRef *engine.Client
	clientRef = engine.NewClient(s2cR, c2sW, func(msg protocol.Message) {
		notifs <- msg
	})
	cleanup = func() {
		_ = clientRef.Shutdown(context.Background())
		_ = c2sW.Close()
		<-srvDone
	}
	return clientRef, store, notifs, cleanup
}

func waitTurnDone(t *testing.T, notifs chan protocol.Message, onApproval func(protocol.ApprovalRequestNotification)) (protocol.TurnDoneNotification, []protocol.ToolResultNotification) {
	t.Helper()
	var results []protocol.ToolResultNotification
	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-notifs:
			switch msg.Method {
			case protocol.NotifyApprovalRequest:
				var ar protocol.ApprovalRequestNotification
				if err := json.Unmarshal(msg.Params, &ar); err == nil && onApproval != nil {
					go onApproval(ar)
				}
			case protocol.NotifyToolResult:
				var tr protocol.ToolResultNotification
				if err := json.Unmarshal(msg.Params, &tr); err == nil {
					results = append(results, tr)
				}
			case protocol.NotifyTurnDone:
				var td protocol.TurnDoneNotification
				if err := json.Unmarshal(msg.Params, &td); err != nil {
					t.Fatalf("decode turn_done: %v", err)
				}
				return td, results
			}
		case <-deadline:
			t.Fatal("timed out waiting for event.turn_done")
		}
	}
}

func TestEngineProtocolLoopApprovalResumeAndHandoff(t *testing.T) {
	workDir := t.TempDir()
	sessDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	prov := &fakeProvider{
		name: "anthropic",
		fn: func(_ context.Context, call int, req provider.StreamRequest, onEvent func(provider.StreamEvent) error) (provider.StreamResult, error) {
			switch call {
			case 1:
				return provider.StreamResult{
					Model: "claude-sonnet-5-5",
					Blocks: []session.ContentBlock{
						{Type: session.BlockToolUse, ID: "r1", Name: "read", Input: json.RawMessage(`{"path":"main.go"}`)},
						{Type: session.BlockToolUse, ID: "b1", Name: "bash", Input: json.RawMessage(`{"command":"echo approved-ok"}`)},
					},
					Usage: provider.Usage{InputTokens: 200, CacheWriteTokens: 500, OutputTokens: 30, CostUSD: 0.003},
				}, nil
			case 2:
				_ = onEvent(provider.StreamEvent{Type: provider.EventTextDelta, Text: "done"})
				return provider.StreamResult{
					Model:  "claude-sonnet-5-5",
					Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "done"}},
					Usage:  provider.Usage{InputTokens: 50, CacheReadTokens: 700, OutputTokens: 10, CostUSD: 0.001},
				}, nil
			case 3:
				// Resumed turn re-reads untouched main.go -> must receive dedup stub via SeedFromEvents.
				return provider.StreamResult{
					Model:  "claude-sonnet-5-5",
					Blocks: []session.ContentBlock{{Type: session.BlockToolUse, ID: "r2", Name: "read", Input: json.RawMessage(`{"path":"main.go"}`)}},
					Usage:  provider.Usage{InputTokens: 30, CacheReadTokens: 750, OutputTokens: 10},
				}, nil
			default:
				return provider.StreamResult{
					Model:  "claude-sonnet-5-5",
					Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "still resident"}},
					Usage:  provider.Usage{InputTokens: 10, CacheReadTokens: 780, OutputTokens: 5},
				}, nil
			}
		},
	}

	cfg := config.Config{
		Provider:    "anthropic",
		Model:       "claude-sonnet-5-5",
		Mode:        session.ModeGuided,
		Effort:      "medium",
		SessionsDir: sessDir,
		WorkDir:     workDir,
		AutoApprove: false,
	}
	client, store, notifs, cleanup := startPipeHarness(t, cfg, prov)
	defer cleanup()

	ctx := context.Background()
	snap, err := client.StartSession(ctx, protocol.SessionStartParams{RepoPath: workDir})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if snap.Effort != "medium" || snap.Mode != session.ModeGuided {
		t.Fatalf("unexpected initial snapshot: %+v", snap)
	}

	// Pre-turn-1 mode and model switch create fresh immutable session logs.
	snap, err = client.SetMode(ctx, session.ModeFrontier)
	if err != nil || snap.Mode != session.ModeFrontier {
		t.Fatalf("pre-turn SetMode frontier: %+v err=%v", snap, err)
	}
	snap, err = client.SetMode(ctx, session.ModeGuided)
	if err != nil || snap.Mode != session.ModeGuided {
		t.Fatalf("pre-turn SetMode guided: %+v err=%v", snap, err)
	}

	if _, err := client.SubmitTurn(ctx, "inspect main.go and run echo"); err != nil {
		t.Fatalf("SubmitTurn: %v", err)
	}
	approvalSeen := false
	td, results := waitTurnDone(t, notifs, func(ar protocol.ApprovalRequestNotification) {
		approvalSeen = true
		_ = client.RespondApproval(context.Background(), ar.RequestID, true, true)
	})
	if td.Error != "" || td.Cancelled || !approvalSeen {
		t.Fatalf("unexpected turn_done: %+v approvalSeen=%v", td, approvalSeen)
	}
	if len(results) != 2 || !strings.Contains(results[1].Content, "approved-ok") {
		t.Fatalf("unexpected tool results: %+v", results)
	}

	approvals, err := client.ListApprovals(ctx)
	if err != nil || len(approvals) != 1 {
		t.Fatalf("expected 1 cached approval, got %+v err=%v", approvals, err)
	}
	if err := client.ClearApprovals(ctx); err != nil {
		t.Fatalf("ClearApprovals: %v", err)
	}
	if approvals, _ = client.ListApprovals(ctx); len(approvals) != 0 {
		t.Fatalf("expected cleared approvals, got %+v", approvals)
	}

	// Mid-thread mode switch must fail.
	if _, err := client.SetMode(ctx, session.ModeFrontier); err == nil {
		t.Fatal("expected mid-thread SetMode to fail")
	}
	// Mid-thread effort change on Anthropic (EffortCacheSafe=false) must warn first.
	effWarn, err := client.SetEffort(ctx, "high", false)
	if err != nil || effWarn.Applied || !effWarn.NeedsConfirmation {
		t.Fatalf("expected effort confirmation warning, got %+v err=%v", effWarn, err)
	}
	effOK, err := client.SetEffort(ctx, "high", true)
	if err != nil || !effOK.Applied || effOK.Effort != "high" {
		t.Fatalf("expected confirmed effort apply, got %+v err=%v", effOK, err)
	}
	// Mid-thread model switch recommends /handoff before confirming.
	modWarn, err := client.SetModel(ctx, "claude-opus-5-6", false)
	if err != nil || modWarn.Applied || !modWarn.SuggestHandoff || !modWarn.NeedsConfirmation {
		t.Fatalf("expected model handoff warning, got %+v err=%v", modWarn, err)
	}

	// Resume verifies chain and re-seeds residency from logged read.
	resumed, err := client.ResumeSession(ctx, snap.SessionID)
	if err != nil || resumed.SessionID != snap.SessionID {
		t.Fatalf("ResumeSession: %+v err=%v", resumed, err)
	}
	if _, err := client.SubmitTurn(ctx, "read main.go again"); err != nil {
		t.Fatalf("SubmitTurn resumed: %v", err)
	}
	td2, results2 := waitTurnDone(t, notifs, nil)
	if td2.Error != "" || len(results2) != 1 || !results2[0].Deduped {
		t.Fatalf("expected dedup hit after resume, got td=%+v results=%+v", td2, results2)
	}

	// Handoff writes handoff.marker to old log and starts linked child session.
	ho, err := client.Handoff(ctx, protocol.HandoffParams{Model: "claude-opus-5-6", Reason: "switch model"})
	if err != nil {
		t.Fatalf("Handoff: %v", err)
	}
	if ho.OldSessionID != snap.SessionID || ho.Snapshot.ParentSessionID != snap.SessionID || ho.Snapshot.Model != "claude-opus-5-6" {
		t.Fatalf("unexpected handoff result: %+v", ho)
	}
	if !strings.Contains(ho.Packet, "parent_session: "+snap.SessionID) {
		t.Fatalf("handoff packet missing parent_session: %s", ho.Packet)
	}
	oldLog, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatalf("reopen old session after handoff: %v", err)
	}
	evs := oldLog.Events()
	_ = oldLog.Close()
	if evs[len(evs)-1].Type != session.EventHandoffMarker {
		t.Fatalf("expected handoff.marker appended to old log, got %s", evs[len(evs)-1].Type)
	}

	// List sessions returns both old and child session.
	list, err := client.ListSessions(ctx, workDir)
	if err != nil || len(list) < 2 {
		t.Fatalf("expected >=2 saved sessions, got %d err=%v", len(list), err)
	}
}

func TestEngineOpenAIEffortCacheSafeAndCancelPairing(t *testing.T) {
	workDir := t.TempDir()
	sessDir := t.TempDir()

	prov := &fakeProvider{
		name: "openai",
		fn: func(ctx context.Context, call int, _ provider.StreamRequest, _ func(provider.StreamEvent) error) (provider.StreamResult, error) {
			if call == 1 {
				return provider.StreamResult{
					Model: "gpt-5.6",
					Blocks: []session.ContentBlock{
						{Type: session.BlockToolUse, ID: "b1", Name: "bash", Input: json.RawMessage(`{"command":"sleep 30"}`)},
						{Type: session.BlockToolUse, ID: "b2", Name: "bash", Input: json.RawMessage(`{"command":"echo never"}`)},
					},
					Usage: provider.Usage{InputTokens: 100, CacheReadTokens: 900, OutputTokens: 10},
				}, nil
			}
			return provider.StreamResult{
				Model:  "gpt-5.6",
				Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "ok"}},
			}, nil
		},
	}

	cfg := config.Config{
		Provider:    "openai",
		Model:       "gpt-5.6",
		Mode:        session.ModeFrontier,
		Effort:      "medium",
		SessionsDir: sessDir,
		WorkDir:     workDir,
		AutoApprove: true,
	}
	client, store, notifs, cleanup := startPipeHarness(t, cfg, prov)
	defer cleanup()

	ctx := context.Background()
	snap, err := client.StartSession(ctx, protocol.SessionStartParams{RepoPath: workDir})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if _, err := client.SubmitTurn(ctx, "run slow commands"); err != nil {
		t.Fatalf("SubmitTurn: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	if err := client.CancelTurn(ctx); err != nil {
		t.Fatalf("CancelTurn: %v", err)
	}
	td, _ := waitTurnDone(t, notifs, nil)
	if !td.Cancelled {
		t.Fatalf("expected cancelled turn, got %+v", td)
	}

	// OpenAI gpt-5.6 marks EffortCacheSafe=true -> applies immediately with no confirm warning.
	eff, err := client.SetEffort(ctx, "high", false)
	if err != nil || !eff.Applied || !eff.CacheSafe || eff.NeedsConfirmation {
		t.Fatalf("expected cache-safe effort apply on gpt-5.6, got %+v err=%v", eff, err)
	}

	// Verify log stayed hash-chained and paired with synthetic [cancelled] tool_results.
	log, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatalf("reopen cancelled session: %v", err)
	}
	defer func() { _ = log.Close() }()
	rendered, err := session.Render(log.Events())
	if err != nil {
		t.Fatalf("Render cancelled session: %v", err)
	}
	if !rendered.Ready() {
		t.Fatalf("expected cancelled session log to stay at a ready turn boundary (pending=%v)", rendered.PendingToolIDs)
	}
}
