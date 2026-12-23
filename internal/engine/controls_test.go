package engine_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

func bashTurnProvider(echo string) *fakeProvider {
	return &fakeProvider{
		name: "anthropic",
		fn: func(_ context.Context, call int, _ provider.StreamRequest, _ func(provider.StreamEvent) error) (provider.StreamResult, error) {
			if call == 1 {
				return provider.StreamResult{
					Model: "claude-sonnet-5-5",
					Blocks: []session.ContentBlock{
						{Type: session.BlockToolUse, ID: "b1", Name: "bash", Input: json.RawMessage(`{"command":"` + echo + `"}`)},
					},
					Usage: provider.Usage{InputTokens: 100, OutputTokens: 10},
				}, nil
			}
			return provider.StreamResult{
				Model:  "claude-sonnet-5-5",
				Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "done"}},
				Usage:  provider.Usage{InputTokens: 20, OutputTokens: 5},
			}, nil
		},
	}
}

func TestPermissionsGateAutoFullAndApproval(t *testing.T) {
	workDir := t.TempDir()
	cfg := config.Config{
		Provider: "anthropic", Model: "claude-sonnet-5-5", Mode: session.ModeGuided,
		Effort: "medium", SessionsDir: t.TempDir(), WorkDir: workDir,
	}
	client, _, notifs, cleanup := startPipeHarness(t, cfg, bashTurnProvider("echo safe-run"))
	defer cleanup()
	ctx := context.Background()
	if _, err := client.StartSession(ctx, protocol.SessionStartParams{RepoPath: workDir}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}

	// auto: safe command runs without an approval prompt.
	if _, err := client.SetPermissions(ctx, "auto"); err != nil {
		t.Fatalf("SetPermissions auto: %v", err)
	}
	if _, err := client.SubmitTurn(ctx, "run echo"); err != nil {
		t.Fatalf("SubmitTurn: %v", err)
	}
	td, results := waitTurnDone(t, notifs, func(ar protocol.ApprovalRequestNotification) {
		t.Errorf("auto mode should not prompt for safe command: %s", ar.Command)
	})
	if td.Error != "" || len(results) != 1 || !strings.Contains(results[0].Content, "safe-run") {
		t.Fatalf("auto turn failed: %+v results=%+v", td, results)
	}
}

func TestPermissionsGateRiskyPromptsAndFullSkips(t *testing.T) {
	workDir := t.TempDir()
	prov := &fakeProvider{
		name: "anthropic",
		fn: func(_ context.Context, call int, _ provider.StreamRequest, _ func(provider.StreamEvent) error) (provider.StreamResult, error) {
			cmd := "echo shutdown" // matches risky pattern, harmless to execute
			if call%2 == 0 {
				return provider.StreamResult{Model: "claude-sonnet-5-5", Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "done"}}, Usage: provider.Usage{InputTokens: 10, OutputTokens: 2}}, nil
			}
			return provider.StreamResult{
				Model:  "claude-sonnet-5-5",
				Blocks: []session.ContentBlock{{Type: session.BlockToolUse, ID: "b1", Name: "bash", Input: json.RawMessage(`{"command":"` + cmd + `"}`)}},
				Usage:  provider.Usage{InputTokens: 100, OutputTokens: 10},
			}, nil
		},
	}
	cfg := config.Config{Provider: "anthropic", Model: "claude-sonnet-5-5", Mode: session.ModeGuided, Effort: "medium", SessionsDir: t.TempDir(), WorkDir: workDir}
	client, _, notifs, cleanup := startPipeHarness(t, cfg, prov)
	defer cleanup()
	ctx := context.Background()
	if _, err := client.StartSession(ctx, protocol.SessionStartParams{RepoPath: workDir}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if _, err := client.SetPermissions(ctx, "auto"); err != nil {
		t.Fatalf("SetPermissions: %v", err)
	}
	if _, err := client.SubmitTurn(ctx, "risky"); err != nil {
		t.Fatalf("SubmitTurn: %v", err)
	}
	prompted := false
	td, _ := waitTurnDone(t, notifs, func(ar protocol.ApprovalRequestNotification) {
		prompted = true
		_ = client.RespondApproval(context.Background(), ar.RequestID, false, false)
	})
	if !prompted || td.Error != "" {
		t.Fatalf("auto mode must prompt for risky command: prompted=%v td=%+v", prompted, td)
	}

	// full: same risky command runs without prompting on a fresh session.
	if _, err := client.SetPermissions(ctx, "full"); err != nil {
		t.Fatalf("SetPermissions full: %v", err)
	}
	if _, err := client.NewSession(ctx, protocol.SessionStartParams{RepoPath: workDir}); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if _, err := client.SubmitTurn(ctx, "risky again"); err != nil {
		t.Fatalf("SubmitTurn full: %v", err)
	}
	td2, results2 := waitTurnDone(t, notifs, func(ar protocol.ApprovalRequestNotification) {
		t.Errorf("full mode must not prompt: %s", ar.Command)
	})
	if td2.Error != "" || len(results2) != 1 || !strings.Contains(results2[0].Content, "shutdown") {
		t.Fatalf("full turn failed: %+v results=%+v", td2, results2)
	}

	st, err := client.Status(ctx)
	if err != nil || st.Permissions != "full" {
		t.Fatalf("status permissions: %+v err=%v", st, err)
	}
	if _, err := client.SetPermissions(ctx, "bogus"); err == nil {
		t.Fatal("expected invalid permissions level to fail")
	}
}

func TestListEffortsPresetFallbackAndLiveCatalog(t *testing.T) {
	workDir := t.TempDir()
	cfg := config.Config{Provider: "codex", Model: "gpt-6-astra", Mode: session.ModeGuided, Effort: "medium", SessionsDir: t.TempDir(), WorkDir: workDir}

	// No cataloger -> preset levels.
	client, _, _, cleanup := startPipeHarness(t, cfg, bashTurnProvider("echo x"))
	if _, err := client.StartSession(context.Background(), protocol.SessionStartParams{RepoPath: workDir}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	res, err := client.ListEfforts(context.Background())
	if err != nil || res.Source != "preset" || len(res.Efforts) == 0 {
		t.Fatalf("preset efforts: %+v err=%v", res, err)
	}
	cleanup()

	// Live catalog with per-model levels wins.
	cp := &catalogProvider{
		fakeProvider: *bashTurnProvider("echo x"),
		models: []provider.ModelInfo{{
			ID: "gpt-6-astra", DisplayName: "GPT-6-Astra", DefaultEffort: "medium", Available: true, QuotaFraction: -1,
			Efforts: []provider.EffortLevel{{ID: "low", Description: "fast"}, {ID: "medium", Description: "balanced"}, {ID: "xhigh", Description: "deepest"}, {ID: "ultra", Description: "auto delegation"}},
		}},
	}
	cp.fakeProvider.name = "codex"
	client2, _, _, cleanup2 := startPipeHarness(t, cfg, cp)
	defer cleanup2()
	if _, err := client2.StartSession(context.Background(), protocol.SessionStartParams{RepoPath: workDir}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	res2, err := client2.ListEfforts(context.Background())
	if err != nil || res2.Source != "live" || len(res2.Efforts) != 4 || res2.Efforts[2].ID != "xhigh" {
		t.Fatalf("live efforts: %+v err=%v", res2, err)
	}
	if !res2.Efforts[1].Default || res2.Current != "medium" {
		t.Fatalf("expected default/current medium: %+v", res2)
	}
	// xhigh is a valid effort now (codex catalog level).
	if _, err := client2.SetEffort(context.Background(), "xhigh", true); err != nil {
		t.Fatalf("SetEffort xhigh: %v", err)
	}
	// Catalog-only levels (ultra) are accepted without a bitmask release.
	if _, err := client2.SetEffort(context.Background(), "ultra", true); err != nil {
		t.Fatalf("SetEffort ultra (catalog-only): %v", err)
	}
	if _, err := client2.SetEffort(context.Background(), "bogus", true); err == nil {
		t.Fatal("expected unknown effort to fail")
	}
}

func TestTracePsAndDiffAfterToolTurn(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "main.go"), []byte("package main\nold\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prov := &fakeProvider{
		name: "anthropic",
		fn: func(_ context.Context, call int, _ provider.StreamRequest, _ func(provider.StreamEvent) error) (provider.StreamResult, error) {
			if call == 1 {
				return provider.StreamResult{
					Model: "claude-sonnet-5-5",
					Blocks: []session.ContentBlock{
						{Type: session.BlockToolUse, ID: "e1", Name: "edit", Input: json.RawMessage(`{"path":"main.go","old_string":"old","new_string":"new"}`)},
						{Type: session.BlockToolUse, ID: "b1", Name: "bash", Input: json.RawMessage(`{"command":"echo trace-ok"}`)},
					},
					Usage: provider.Usage{InputTokens: 100, OutputTokens: 20},
				}, nil
			}
			return provider.StreamResult{Model: "claude-sonnet-5-5", Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "done"}}, Usage: provider.Usage{InputTokens: 10, OutputTokens: 2}}, nil
		},
	}
	cfg := config.Config{Provider: "anthropic", Model: "claude-sonnet-5-5", Mode: session.ModeGuided, Effort: "medium", SessionsDir: t.TempDir(), WorkDir: workDir, AutoApprove: true}
	client, _, notifs, cleanup := startPipeHarness(t, cfg, prov)
	defer cleanup()
	ctx := context.Background()
	if _, err := client.StartSession(ctx, protocol.SessionStartParams{RepoPath: workDir}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if _, err := client.SubmitTurn(ctx, "edit and echo"); err != nil {
		t.Fatalf("SubmitTurn: %v", err)
	}
	if td, _ := waitTurnDone(t, notifs, nil); td.Error != "" {
		t.Fatalf("turn error: %+v", td)
	}

	tr, err := client.Trace(ctx)
	if err != nil || len(tr.Entries) < 5 {
		t.Fatalf("trace: %+v err=%v", tr, err)
	}
	kinds := map[string]bool{}
	for _, en := range tr.Entries {
		kinds[en.Kind] = true
		if en.Bytes <= 0 {
			t.Fatalf("trace entry missing payload size: %+v", en)
		}
	}
	for _, k := range []string{"session", "user", "assistant", "tool", "usage"} {
		if !kinds[k] {
			t.Fatalf("trace missing kind %q: %+v", k, tr.Entries)
		}
	}

	ps, err := client.Ps(ctx, "")
	if err != nil || len(ps.Commands) != 1 || ps.Commands[0].Command != "echo trace-ok" {
		t.Fatalf("ps list: %+v err=%v", ps, err)
	}
	full, err := client.Ps(ctx, "last")
	if err != nil || full.Entry == nil || !strings.Contains(full.Entry.Output, "trace-ok") {
		t.Fatalf("ps last: %+v err=%v", full, err)
	}
	if _, err := client.Ps(ctx, "nope"); err == nil {
		t.Fatal("expected unknown ps id to fail")
	}

	df, err := client.Diff(ctx, "")
	if err != nil || !strings.Contains(df.Diff, "+new") || df.Path == "" {
		t.Fatalf("diff latest: %+v err=%v", df, err)
	}
	if _, err := client.Diff(ctx, "e1"); err != nil {
		t.Fatalf("diff by id: %v", err)
	}
}

func TestProviderListSwitchAndLoginValidation(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "test-key")
	t.Setenv("ANTHROPIC_API_KEY", "")
	workDir := t.TempDir()
	cfg := config.Config{
		Provider: "anthropic", Model: "claude-sonnet-5-5", Mode: session.ModeGuided, Effort: "medium",
		SessionsDir: t.TempDir(), WorkDir: workDir, ConfigPath: filepath.Join(t.TempDir(), "config.json"),
	}
	client, _, _, cleanup := startPipeHarness(t, cfg, bashTurnProvider("echo x"))
	defer cleanup()
	ctx := context.Background()
	if _, err := client.StartSession(ctx, protocol.SessionStartParams{RepoPath: workDir}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}

	list, err := client.ListProviders(ctx)
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	var gemini *protocol.ProviderEntry
	for i := range list.Providers {
		if list.Providers[i].ID == "gemini" {
			gemini = &list.Providers[i]
		}
	}
	if gemini == nil || !gemini.Ready {
		t.Fatalf("gemini should be ready via env key: %+v", list.Providers)
	}

	res, err := client.SwitchProvider(ctx, "gemini")
	if err != nil || res.Snapshot.Provider != "gemini" || res.Snapshot.Model != "gemini-2.5-flash" {
		t.Fatalf("SwitchProvider gemini: %+v err=%v", res, err)
	}
	// Switch starts a fresh session (provider is pinned in session.start).
	if res.Snapshot.Turns != 0 {
		t.Fatalf("expected fresh session after switch: %+v", res.Snapshot)
	}
	if _, err := client.SwitchProvider(ctx, "does-not-exist"); err == nil {
		t.Fatal("expected unknown provider to fail")
	}
	if err := client.Login(ctx, "bogus"); err == nil {
		t.Fatal("expected unknown login target to fail")
	}
}