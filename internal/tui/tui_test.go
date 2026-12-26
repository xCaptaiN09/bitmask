package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

type fakeClient struct {
	submitted        []string
	cancelled        int
	shutdown         int
	approvalReqID    string
	approvalOK       bool
	approvalCache    bool
	effortSet        string
	effortConfirm    bool
	modelSet         string
	modelConfirm     bool
	handoffModel     string
	resumedID        string
	clearedAppr      int
	sessions         []session.SessionMeta
	shellCmds        []string
	exportPath       string
	undoCalls        int
	sandboxMode      string
	switchedProvider string
	permsSet         string
	thinkingSet      *bool
	psID             string
	diffID           string
	loginProvider    string
}

func (f *fakeClient) StartSession(context.Context, protocol.SessionStartParams) (protocol.SessionSnapshot, error) {
	return protocol.SessionSnapshot{SessionID: "20261223T060000Z-abcdef01", Mode: session.ModeGuided, Model: "claude-sonnet-5-5", Effort: "medium"}, nil
}
func (f *fakeClient) NewSession(context.Context, protocol.SessionStartParams) (protocol.SessionSnapshot, error) {
	return protocol.SessionSnapshot{SessionID: "20261223T060100Z-11112222", Mode: session.ModeGuided, Model: "claude-sonnet-5-5", Effort: "medium"}, nil
}
func (f *fakeClient) ResumeSession(_ context.Context, id string) (protocol.SessionSnapshot, error) {
	f.resumedID = id
	return protocol.SessionSnapshot{SessionID: id, Mode: session.ModeGuided, Model: "claude-sonnet-5-5", Effort: "medium", Turns: 3, CacheState: "COLD", CostUSD: 0.012}, nil
}
func (f *fakeClient) ListSessions(context.Context, string) ([]session.SessionMeta, error) {
	return f.sessions, nil
}
func (f *fakeClient) SubmitTurn(_ context.Context, text string) (protocol.TurnSubmitResult, error) {
	f.submitted = append(f.submitted, text)
	return protocol.TurnSubmitResult{Accepted: true}, nil
}
func (f *fakeClient) CancelTurn(context.Context) error {
	f.cancelled++
	return nil
}
func (f *fakeClient) SetEffort(_ context.Context, effort string, confirm bool) (protocol.EffortSetResult, error) {
	f.effortSet = effort
	f.effortConfirm = confirm
	if !confirm {
		return protocol.EffortSetResult{NeedsConfirmation: true, Warning: "effort cache bust"}, nil
	}
	return protocol.EffortSetResult{Applied: true, Effort: effort, CacheSafe: false}, nil
}
func (f *fakeClient) SetModel(_ context.Context, model string, confirm bool) (protocol.ModelSetResult, error) {
	f.modelSet = model
	f.modelConfirm = confirm
	if !confirm {
		return protocol.ModelSetResult{NeedsConfirmation: true, SuggestHandoff: true, Warning: "model re-bill warning"}, nil
	}
	return protocol.ModelSetResult{Applied: true, Model: model, SessionID: "20261223T060000Z-abcdef01"}, nil
}
func (f *fakeClient) SetMode(_ context.Context, mode session.Mode) (protocol.SessionSnapshot, error) {
	return protocol.SessionSnapshot{SessionID: "20261223T060000Z-abcdef01", Mode: mode, Model: "claude-sonnet-5-5", Effort: "medium"}, nil
}
func (f *fakeClient) Handoff(_ context.Context, p protocol.HandoffParams) (protocol.HandoffResult, error) {
	f.handoffModel = p.Model
	return protocol.HandoffResult{
		OldSessionID: "20261223T060000Z-abcdef01",
		Snapshot:     protocol.SessionSnapshot{SessionID: "20261223T060200Z-9999aaaa", Mode: session.ModeGuided, Model: p.Model, Effort: "medium"},
		Packet:       "# Handoff Packet",
	}, nil
}
func (f *fakeClient) GetCost(context.Context) (protocol.CostStatus, error) {
	return protocol.CostStatus{CostUSD: 0.042, Turns: 4, InputTokens: 500, CacheReadTokens: 4500, OutputTokens: 200, CacheHitRatio: 0.9, ReconcileRatio: 1.05, CacheState: "WARM"}, nil
}
func (f *fakeClient) ListApprovals(context.Context) ([]protocol.ApprovalEntry, error) {
	return []protocol.ApprovalEntry{{Hash: "abcdef123456", Command: "go test ./..."}}, nil
}
func (f *fakeClient) ClearApprovals(context.Context) error {
	f.clearedAppr++
	return nil
}
func (f *fakeClient) RespondApproval(_ context.Context, reqID string, approved, cache bool) error {
	f.approvalReqID = reqID
	f.approvalOK = approved
	f.approvalCache = cache
	return nil
}
func (f *fakeClient) RunShell(_ context.Context, command string) (protocol.ShellRunResult, error) {
	f.shellCmds = append(f.shellCmds, command)
	return protocol.ShellRunResult{Output: "ok"}, nil
}
func (f *fakeClient) InitAgentsDoc(context.Context) (protocol.InitDocResult, error) {
	return protocol.InitDocResult{Path: "/repo/AGENTS.md", Created: true}, nil
}
func (f *fakeClient) ExportSession(_ context.Context, path string) (protocol.ExportResult, error) {
	f.exportPath = path
	return protocol.ExportResult{Path: "/repo/out.md", Bytes: 100}, nil
}
func (f *fakeClient) ListCheckpoints(context.Context) (protocol.CheckpointListResult, error) {
	return protocol.CheckpointListResult{Enabled: true, Checkpoints: []protocol.CheckpointEntry{{Ref: "refs/bitmask/s/0001", Label: "turn 1", Created: "2026-12-23 06:00:00"}}}, nil
}
func (f *fakeClient) Undo(context.Context) (protocol.UndoResult, error) {
	f.undoCalls++
	return protocol.UndoResult{Restored: "turn 1", Remaining: 0}, nil
}
func (f *fakeClient) SetSandbox(_ context.Context, mode string) (protocol.SandboxSetResult, error) {
	f.sandboxMode = mode
	return protocol.SandboxSetResult{Mode: mode, Available: true}, nil
}
func (f *fakeClient) Fork(context.Context) (protocol.SessionSnapshot, error) {
	return protocol.SessionSnapshot{SessionID: "20261223T060300Z-fork0001", Mode: session.ModeGuided, Model: "claude-sonnet-5-5", Effort: "medium"}, nil
}
func (f *fakeClient) ListMCP(context.Context) (protocol.MCPListResult, error) {
	return protocol.MCPListResult{}, nil
}
func (f *fakeClient) ListModels(context.Context) (protocol.ModelsListResult, error) {
	return protocol.ModelsListResult{
		Provider: "codex",
		Source:   "live",
		Models: []protocol.ModelInfo{
			{ID: "gpt-6-astra", DisplayName: "GPT-6-Astra", ContextWindow: 272000, DefaultEffort: "low", Available: true, QuotaFraction: -1},
			{ID: "gpt-5.6-luna", DisplayName: "GPT-5.6-Luna", ContextWindow: 272000, Available: true, QuotaFraction: -1},
			{ID: "claude-opus-5-5-disabled", DisplayName: "Claude Opus 5.5", Available: false, QuotaFraction: 0, LockedNote: "not in your plan"},
		},
	}, nil
}
func (f *fakeClient) ListEfforts(context.Context) (protocol.EffortsListResult, error) {
	return protocol.EffortsListResult{
		Model:   "gpt-6-astra",
		Source:  "live",
		Current: "medium",
		Efforts: []protocol.EffortLevel{
			{ID: "low", Description: "fast replies"},
			{ID: "medium", Description: "balanced", Default: true},
			{ID: "high", Description: "deep reasoning"},
		},
	}, nil
}
func (f *fakeClient) ListProviders(context.Context) (protocol.ProvidersListResult, error) {
	return protocol.ProvidersListResult{
		Active: "codex",
		Providers: []protocol.ProviderEntry{
			{ID: "codex", Name: "ChatGPT / Codex", Tag: "SUBSCRIPTION", Active: true, Ready: true, Detail: "dev@example.com"},
			{ID: "gemini", Name: "Gemini", Tag: "FREE TIER", Ready: true, Detail: "$GEMINI_API_KEY"},
			{ID: "anthropic", Name: "Anthropic", Ready: false, Note: "no key — /setup"},
		},
	}, nil
}
func (f *fakeClient) SwitchProvider(_ context.Context, id string) (protocol.ProviderSetResult, error) {
	f.switchedProvider = id
	return protocol.ProviderSetResult{
		Snapshot: protocol.SessionSnapshot{SessionID: "20261223T070000Z-prov0001", Provider: id, Mode: session.ModeGuided, Model: "gemini-2.5-flash", Effort: "medium"},
		Note:     "saved — next launch starts here",
	}, nil
}
func (f *fakeClient) SetPermissions(_ context.Context, level string) (protocol.PermissionsSetResult, error) {
	f.permsSet = level
	return protocol.PermissionsSetResult{Level: level, Note: "applied"}, nil
}
func (f *fakeClient) SetThinking(_ context.Context, show bool) error {
	f.thinkingSet = &show
	return nil
}
func (f *fakeClient) Trace(context.Context) (protocol.TraceResult, error) {
	return protocol.TraceResult{Entries: []protocol.TraceEntry{
		{Seq: 0, Time: "06:00:00", Kind: "session", Detail: "codex · gpt-6-astra · guided", Bytes: 1200},
		{Seq: 1, Time: "06:00:05", Kind: "user", Detail: "fix the bug", Bytes: 80, DurationMS: 5000},
		{Seq: 2, Time: "06:00:09", Kind: "tool", Detail: "bash exit=0", Bytes: 400, DurationMS: 4000},
	}}, nil
}
func (f *fakeClient) Ps(_ context.Context, id string) (protocol.PsResult, error) {
	f.psID = id
	if id != "" {
		exit := 0
		return protocol.PsResult{Entry: &protocol.PsEntry{ID: "tu-1", Command: "go test ./...", ExitCode: &exit, Bytes: 12, Output: "ok  \tbitmask\t0.2s"}}, nil
	}
	exit := 0
	return protocol.PsResult{Commands: []protocol.PsEntry{{ID: "tu-1", Command: "go test ./...", ExitCode: &exit, Bytes: 12, Time: "06:00:09"}}}, nil
}
func (f *fakeClient) Diff(_ context.Context, id string) (protocol.DiffResult, error) {
	f.diffID = id
	return protocol.DiffResult{ID: "tu-2", Path: "main.go", Diff: "--- a/main.go\n+++ b/main.go\n@@ -1,1 +1,1 @@\n-old\n+new"}, nil
}
func (f *fakeClient) Login(_ context.Context, provider string) error {
	f.loginProvider = provider
	return nil
}
func (f *fakeClient) Status(context.Context) (protocol.StatusResult, error) {
	return protocol.StatusResult{
		Snapshot:     protocol.SessionSnapshot{SessionID: "20261223T060000Z-abcdef01", Mode: session.ModeGuided, Model: "gpt-6-astra", Effort: "medium", Turns: 2, ContextWindow: 272000, LastPromptTokens: 2600, CacheState: "COLD"},
		Provider:     "codex",
		AuthMethod:   "oauth",
		AccountEmail: "dev@example.com",
		Plan:         "plus",
		Sandbox:      "workspace-write",
		Checkpoints:  true,
		Version:      "test",
	}, nil
}
func (f *fakeClient) Shutdown(context.Context) error {
	f.shutdown++
	return nil
}

func runCmd(m Model, cmd tea.Cmd) Model {
	if cmd == nil {
		return m
	}
	msg := cmd()
	if msg == nil {
		return m
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			m = runCmd(m, sub)
		}
		return m
	}
	next, _ := m.Update(msg)
	return next.(Model)
}

func typeText(m Model, s string) Model {
	for _, r := range s {
		next, _ := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = next.(Model)
	}
	return m
}

func pushProto(t *testing.T, m Model, method string, params any) Model {
	t.Helper()
	msg, err := protocol.NewNotification(method, params)
	if err != nil {
		t.Fatalf("NewNotification: %v", err)
	}
	next, _ := m.Update(protoMsg{msg: msg})
	return next.(Model)
}

func TestTUIViewStreamingDiffAndStatusBar(t *testing.T) {
	fc := &fakeClient{}
	m := New(Config{
		Client: fc,
		InitialSnap: protocol.SessionSnapshot{
			SessionID:         "20261223T060000Z-abcdef01",
			Mode:              session.ModeGuided,
			Model:             "claude-sonnet-5-5",
			Effort:            "medium",
			CacheState:        "WARM",
			CacheTTLRemainSec: 220,
			LastPromptTokens:  12400,
			ContextWindow:     200000,
			CostUSD:           0.0123,
			CacheHitRatio:     0.92,
		},
	})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m = next.(Model)
	next, _ = m.Update(tea.BackgroundColorMsg{})
	m = next.(Model)

	v := m.View()
	if !v.AltScreen || v.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("expected declarative AltScreen and MouseModeCellMotion, got %+v", v)
	}
	for _, want := range []string{"abcdef01", "guided", "claude-sonnet-5-5", "medium", "WARM 3m40s", "92%", "12.4K/200.0K", "$0.0123"} {
		if !strings.Contains(v.Content, want) {
			t.Fatalf("status bar missing %q in:\n%s", want, v.Content)
		}
	}

	m = pushProto(t, m, protocol.NotifyStream, protocol.StreamNotification{Type: "thinking_delta", Thinking: "planning edit"})
	if !strings.Contains(m.View().Content, "thinking… (13 chars)") {
		t.Fatalf("expected compact thinking indicator:\n%s", m.View().Content)
	}

	m = pushProto(t, m, protocol.NotifyStream, protocol.StreamNotification{Type: "text_delta", Text: "updating main.go"})
	if strings.Contains(m.View().Content, "thinking…") || !strings.Contains(m.View().Content, "updating main.go") {
		t.Fatalf("expected thinking collapsed and streamed text shown:\n%s", m.View().Content)
	}

	m = pushProto(t, m, protocol.NotifyStream, protocol.StreamNotification{Type: "tool_use_start", ToolName: "edit"})
	m = pushProto(t, m, protocol.NotifyToolResult, protocol.ToolResultNotification{
		ToolName: "edit",
		Diff:     "--- a/main.go\n+++ b/main.go\n@@ -1,1 +1,1 @@\n-old\n+new",
	})
	m = pushProto(t, m, protocol.NotifyTurnDone, protocol.TurnDoneNotification{
		Cost: protocol.CostStatus{CacheState: "WARM", CacheHitRatio: 0.95, LastPromptTokens: 13000, ContextWindow: 200000, CostUSD: 0.02},
	})
	content := m.View().Content
	for _, want := range []string{"✓ edit", "-old", "+new", "95%", "13.0K/200.0K", "$0.0200"} {
		if !strings.Contains(content, want) {
			t.Fatalf("expected %q in rendered view:\n%s", want, content)
		}
	}
}

func TestTUIApprovalConfirmResumeSlashAndCtrlC(t *testing.T) {
	fc := &fakeClient{
		sessions: []session.SessionMeta{
			{SessionID: "sess-aaa", Mode: session.ModeGuided, Model: "m1", Turns: 2, Title: "first"},
			{SessionID: "sess-bbb", Mode: session.ModeFrontier, Model: "m2", Turns: 5, Title: "second"},
		},
	}
	m := New(Config{
		Client: fc,
		InitialSnap: protocol.SessionSnapshot{
			SessionID:  "20261223T060000Z-abcdef01",
			Mode:       session.ModeGuided,
			Model:      "claude-sonnet-5-5",
			Effort:     "medium",
			TurnActive: true,
		},
	})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m = next.(Model)

	// Ctrl+C while TurnActive cancels turn instead of quitting.
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	m = runCmd(next.(Model), cmd)
	if fc.cancelled != 1 || fc.shutdown != 0 {
		t.Fatalf("expected active Ctrl+C to cancel turn only, got cancelled=%d shutdown=%d", fc.cancelled, fc.shutdown)
	}

	// Shift+Enter inserts newline; Enter submits.
	m = typeText(m, "line1")
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	m = next.(Model)
	m = typeText(m, "line2")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if len(fc.submitted) != 1 || fc.submitted[0] != "line1\nline2" {
		t.Fatalf("expected multiline submit, got %+v", fc.submitted)
	}

	// /effort warning -> y confirms.
	m = typeText(m, "/effort high")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if !strings.Contains(m.View().Content, "effort cache bust") {
		t.Fatalf("expected effort confirmation prompt in view:\n%s", m.View().Content)
	}
	next, cmd = m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	m = runCmd(next.(Model), cmd)
	if fc.effortSet != "high" || !fc.effortConfirm {
		t.Fatalf("expected confirmed effort set, got %q confirm=%v", fc.effortSet, fc.effortConfirm)
	}

	// /model warning -> h triggers handoff.
	m = typeText(m, "/model claude-opus-5-6")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if !strings.Contains(m.View().Content, "[h] handoff") {
		t.Fatalf("expected model handoff prompt in view:\n%s", m.View().Content)
	}
	next, cmd = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = runCmd(next.(Model), cmd)
	if fc.handoffModel != "claude-opus-5-6" {
		t.Fatalf("expected handoff to claude-opus-5-6, got %q", fc.handoffModel)
	}

	// /resume picker -> j -> enter selects sess-bbb.
	m = typeText(m, "/resume")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if !strings.Contains(m.View().Content, "sess-bbb") {
		t.Fatalf("expected resume picker listing sessions:\n%s", m.View().Content)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m = next.(Model)
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if fc.resumedID != "sess-bbb" {
		t.Fatalf("expected resume of sess-bbb, got %q", fc.resumedID)
	}

	// /cost, /approvals clear, /clear (viewport only).
	m = typeText(m, "/cost")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if !strings.Contains(m.View().Content, "$0.0420") {
		t.Fatalf("expected /cost breakdown in viewport:\n%s", m.View().Content)
	}
	m = typeText(m, "/approvals clear")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if fc.clearedAppr != 1 {
		t.Fatalf("expected ClearApprovals called once, got %d", fc.clearedAppr)
	}
	m = typeText(m, "/clear")
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	if !strings.Contains(m.View().Content, "enter send") {
		t.Fatalf("expected cleared welcome view:\n%s", m.View().Content)
	}
}

func TestTUIMarkdownAutocompleteHistoryAndSpinner(t *testing.T) {
	fc := &fakeClient{}
	m := New(Config{
		Client: fc,
		InitialSnap: protocol.SessionSnapshot{
			SessionID: "20261223T060000Z-abcdef01",
			Mode:      session.ModeGuided,
			Model:     "claude-sonnet-5-5",
			Effort:    "medium",
			RepoPath:  "/home/dev/bitmask",
		},
	})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m = next.(Model)

	// Welcome banner shows repo and key hints.
	if !strings.Contains(m.View().Content, "/home/dev/bitmask") || !strings.Contains(m.View().Content, "tab complete") {
		t.Fatalf("welcome banner incomplete:\n%s", m.View().Content)
	}

	// Slash hint strip + tab completion.
	m = typeText(m, "/ef")
	hintView := m.View().Content
	if !strings.Contains(hintView, "tab:") || !strings.Contains(hintView, "/effort") {
		t.Fatalf("expected slash hint strip:\n%s", hintView)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(Model)
	if m.input.Value() != "/effort" {
		t.Fatalf("expected tab completion '/effort', got %q", m.input.Value())
	}
	m.input.Reset()

	// Prompt history via up/down.
	m = typeText(m, "first prompt")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m = next.(Model)
	if m.input.Value() != "first prompt" {
		t.Fatalf("expected history recall 'first prompt', got %q", m.input.Value())
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(Model)
	if m.input.Value() != "" {
		t.Fatalf("expected draft restored to empty, got %q", m.input.Value())
	}

	// Spinner advances while TurnActive and stops on turn_done.
	prevIdx := m.spinIdx
	next, tickCmd := m.Update(spinTickMsg{})
	m = next.(Model)
	wantIdx := (prevIdx + 1) % len(spinnerFrames)
	if tickCmd == nil || m.spinIdx != wantIdx || !strings.Contains(m.View().Content, spinnerFrames[wantIdx]) {
		t.Fatalf("expected active spinner frame %s (idx %d), got idx=%d tick=%v view=\n%s", spinnerFrames[wantIdx], wantIdx, m.spinIdx, tickCmd != nil, m.View().Content)
	}
	m = pushProto(t, m, protocol.NotifyStream, protocol.StreamNotification{Type: "text_delta", Text: "# Title\n**bold** and `code`\n```go\nfmt.Println(1)"})
	content := m.View().Content
	for _, want := range []string{"Title", "bold", "code", "── go", "fmt.Println(1)"} {
		if !strings.Contains(content, want) {
			t.Fatalf("markdown view missing %q:\n%s", want, content)
		}
	}
	m = pushProto(t, m, protocol.NotifyTurnDone, protocol.TurnDoneNotification{})
	_, idleTick := m.Update(spinTickMsg{})
	if idleTick != nil {
		t.Fatal("expected spinner to stop ticking when idle")
	}
}

func TestTUINarrow80ColumnStatusBarAndWelcomeNoClip(t *testing.T) {
	m := New(Config{
		Client: &fakeClient{},
		InitialSnap: protocol.SessionSnapshot{
			SessionID:         "20261223T060000Z-abcdef01",
			Mode:              session.ModeGuided,
			Model:             "claude-sonnet-5-5",
			Effort:            "medium",
			CacheState:        "WARM",
			CacheTTLRemainSec: 220,
			LastPromptTokens:  12400,
			ContextWindow:     200000,
			CostUSD:           0.0123,
			CacheHitRatio:     0.92,
		},
	})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	content := next.(Model).View().Content
	// Ensure 80-column header shows model, effort, cache, ctx, cost, and wrapped help hint.
	for _, want := range []string{"abcdef01", "WARM 3m40s", "92%", "12.4K/200.0K", "$0.0123", "/help"} {
		if !strings.Contains(content, want) {
			t.Fatalf("80-column view clipped %q:\n%s", want, content)
		}
	}
}

func TestSetupWizardGeminiPresetAndLogo(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	presets := []SetupPreset{
		{
			ID: "gemini", Name: "Gemini", Tag: "FREE TIER",
			Description: "Google AI Studio", Provider: "openai",
			BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai/",
			EnvVar:  "GEMINI_API_KEY", Models: []string{"gemini-2.5-flash", "gemini-2.5-pro"},
			DefaultModel: "gemini-2.5-flash",
		},
	}
	var saved SetupResult
	m := newSetupModel(SetupConfig{
		ConfigPath: "/tmp/test/config.json",
		Presets:    presets,
		Save: func(res SetupResult) error {
			saved = res
			return nil
		},
	})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 90, Height: 28})
	m = next.(setupModel)
	if !strings.Contains(m.View().Content, "FREE TIER") || !strings.Contains(m.View().Content, "Choose a provider") {
		t.Fatalf("setup screen missing preset info:\n%s", m.View().Content)
	}
	// Select Gemini -> no base URL typing required!
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(setupModel)
	if m.step != stepAPIKey {
		t.Fatalf("expected direct jump to stepAPIKey, got %v", m.step)
	}
	for _, r := range "gem-secret-key" {
		next, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = next.(setupModel)
	}
	if strings.Contains(m.View().Content, "gem-secret-key") {
		t.Fatalf("setup masked input leaked secret key")
	}
	// Confirm key -> model picker -> gemini-2.5-flash -> guided -> medium -> saved.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(setupModel)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // gemini-2.5-flash
	m = next.(setupModel)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // guided
	m = next.(setupModel)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // medium
	m = next.(setupModel)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // accent: emerald (default)
	m = next.(setupModel)
	if !m.done || saved.Provider != "openai" || saved.BaseURL != "https://generativelanguage.googleapis.com/v1beta/openai/" || saved.APIKey != "gem-secret-key" || saved.Model != "gemini-2.5-flash" || saved.Mode != "guided" || saved.Effort != "medium" || saved.Accent != "emerald" {
		t.Fatalf("unexpected saved setup result: done=%v saved=%+v", m.done, saved)
	}

	// Banner is the three-line block wordmark; status bar stays compact text.
	full, mini := buildLogo(true, "")
	if strings.Count(full, "\n") != 2 || !strings.Contains(full, wordmarkRows[0]) || !strings.Contains(full, markRows[1]) {
		t.Fatalf("logo must be the three-line block wordmark: %q", full)
	}
	if !strings.Contains(mini, "bitmask") || strings.Contains(mini, "\n") {
		t.Fatalf("mini brand missing wordmark: %q", mini)
	}
}

func TestTUIApprovalKeysOnceCacheDenyAndIdleQuit(t *testing.T) {
	for _, tc := range []struct {
		key       rune
		wantOK    bool
		wantCache bool
	}{
		{'y', true, false},
		{'a', true, true},
		{'n', false, false},
	} {
		fc := &fakeClient{}
		m := New(Config{Client: fc})
		next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
		m = next.(Model)

		m = pushProto(t, m, protocol.NotifyApprovalRequest, protocol.ApprovalRequestNotification{
			RequestID: "apr-1", Command: "rm -f tmp.txt",
		})
		if !strings.Contains(m.View().Content, "[y] once  [a] allow & cache  [n] deny") {
			t.Fatalf("approval prompt missing:\n%s", m.View().Content)
		}
		next, cmd := m.Update(tea.KeyPressMsg{Code: tc.key, Text: string(tc.key)})
		m = runCmd(next.(Model), cmd)
		if fc.approvalReqID != "apr-1" || fc.approvalOK != tc.wantOK || fc.approvalCache != tc.wantCache {
			t.Fatalf("key %q -> got id=%q ok=%v cache=%v, want ok=%v cache=%v",
				tc.key, fc.approvalReqID, fc.approvalOK, fc.approvalCache, tc.wantOK, tc.wantCache)
		}
	}

	// Idle Ctrl+C calls Shutdown and quits.
	fc := &fakeClient{}
	m := New(Config{Client: fc})
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	m = runCmd(next.(Model), cmd)
	if fc.shutdown != 1 {
		t.Fatalf("expected idle Ctrl+C to call Shutdown, got %d", fc.shutdown)
	}
}

func TestSlashPaletteNavigateSelectAndDismiss(t *testing.T) {
	fc := &fakeClient{}
	m := New(Config{Client: fc})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// Bare "/" opens the full palette.
	m = typeText(m, "/")
	view := m.View().Content
	if !strings.Contains(view, "tab:") || !strings.Contains(view, "/model") || !strings.Contains(view, "/status") {
		t.Fatalf("palette missing entries:\n%s", view)
	}
	// Down moves selection to /effort; enter opens its live picker (no typing).
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(Model)
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if m.picker == nil || m.picker.kind != pickerEffort {
		t.Fatalf("expected effort picker to open, got %+v", m.picker)
	}
	if !strings.Contains(m.View().Content, "deep reasoning") {
		t.Fatalf("effort picker missing live levels:\n%s", m.View().Content)
	}
	// Esc backs out of the picker.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(Model)
	if m.picker != nil {
		t.Fatal("esc should close the picker")
	}
	// Tab still completes arg commands for power users.
	m.input.Reset()
	m = typeText(m, "/att")
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(Model)
	if m.input.Value() != "/attach " {
		t.Fatalf("expected tab completion '/attach ', got %q", m.input.Value())
	}
	// Esc dismisses the palette while typing a prefix.
	m.input.Reset()
	m = typeText(m, "/mo")
	if len(m.paletteMatches()) == 0 {
		t.Fatal("expected palette for /mo")
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(Model)
	if len(m.paletteMatches()) != 0 {
		t.Fatal("esc should dismiss palette")
	}
	// Typing again re-opens it.
	m = typeText(m, "d")
	if len(m.paletteMatches()) == 0 {
		t.Fatal("typing should re-open palette")
	}
}

func TestModelPickerListsPlanModelsAndSelects(t *testing.T) {
	fc := &fakeClient{}
	m := New(Config{Client: fc, InitialSnap: protocol.SessionSnapshot{
		SessionID: "20261223T060000Z-abcdef01", Mode: session.ModeGuided, Model: "gpt-6-astra", Effort: "medium", Provider: "codex",
	}})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	m = typeText(m, "/model")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if m.picker == nil || m.picker.kind != pickerModels {
		t.Fatal("bare /model should open the plan picker")
	}
	view := m.View().Content
	if !strings.Contains(view, "GPT-6-Astra") || !strings.Contains(view, "locked") || !strings.Contains(view, "●") {
		t.Fatalf("picker missing models/locked/current marker:\n%s", view)
	}
	// Picker lives at the bottom: the transcript/welcome stays visible above it.
	if !strings.Contains(view, "cache-first coding agent") {
		t.Fatalf("model picker should not replace the transcript:\n%s", view)
	}
	// Move to gpt-5.6-luna and select it.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(Model)
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if fc.modelSet != "gpt-5.6-luna" {
		t.Fatalf("expected model set to gpt-5.6-luna, got %q", fc.modelSet)
	}
	if m.picker != nil {
		t.Fatal("picker should close after selection")
	}
}

func TestStatusCommandShowsAccountPlanAndUsage(t *testing.T) {
	fc := &fakeClient{}
	m := New(Config{Client: fc})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)
	m = typeText(m, "/status")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	view := m.View().Content
	for _, want := range []string{"dev@example.com", "plan: plus", "oauth", "sandbox workspace-write", "context 2.6K/272.0K"} {
		if !strings.Contains(view, want) {
			t.Fatalf("status output missing %q:\n%s", want, view)
		}
	}
}

func TestSlashPaletteScrollsThroughAllCommands(t *testing.T) {
	m := New(Config{Client: &fakeClient{}})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m = next.(Model)
	m = typeText(m, "/")

	total := len(matchingSlash("/"))
	if total <= m.pickerMaxRows() {
		t.Fatalf("test needs more commands than the window: %d <= %d", total, m.pickerMaxRows())
	}
	// Initially the tail is hidden and a "more" indicator is shown.
	view := m.View().Content
	if !strings.Contains(view, "↓") || !strings.Contains(view, "more") {
		t.Fatalf("expected scroll-down indicator:\n%s", view)
	}
	if strings.Contains(view, "/exit") {
		t.Fatalf("tail command should be off-screen initially:\n%s", view)
	}
	// End jumps to the last command; the window scrolls and shows an up indicator.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	m = next.(Model)
	view = m.View().Content
	if !strings.Contains(view, "/exit") || !strings.Contains(view, "↑") {
		t.Fatalf("end should scroll to /exit with up indicator:\n%s", view)
	}
	if m.slashIdx != total-1 {
		t.Fatalf("expected selection at last command, got %d/%d", m.slashIdx, total-1)
	}
	// Stepping down past the window edge keeps the selection visible.
	m.slashIdx = 0
	m.slashTop = 0
	for i := 0; i < m.pickerMaxRows()+3; i++ {
		next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		m = next.(Model)
	}
	if m.slashTop == 0 {
		t.Fatal("window should scroll once selection passes the visible rows")
	}
	view = m.View().Content
	sel := matchingSlash("/")[m.slashIdx].name
	if !strings.Contains(view, sel) {
		t.Fatalf("selected command %s not visible after scrolling:\n%s", sel, view)
	}
}

func TestEffortProviderPermissionsPickersSelectWithoutTyping(t *testing.T) {
	fc := &fakeClient{}
	m := New(Config{Client: fc, InitialSnap: protocol.SessionSnapshot{
		SessionID: "20261223T060000Z-abcdef01", Mode: session.ModeGuided, Model: "gpt-6-astra", Effort: "medium", Provider: "codex",
	}})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// /effort -> live levels -> down to high -> enter applies.
	m = typeText(m, "/effort")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if m.picker == nil || m.picker.kind != pickerEffort {
		t.Fatal("expected effort picker")
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown}) // medium -> high
	m = next.(Model)
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if fc.effortSet != "high" {
		t.Fatalf("expected effort high, got %q", fc.effortSet)
	}
	// Dismiss the mid-thread cache-bust confirmation before the next command.
	next, _ = m.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
	m = next.(Model)

	// /provider -> gemini row -> enter switches.
	m = typeText(m, "/provider")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if m.picker == nil || m.picker.kind != pickerProviders {
		t.Fatal("expected provider picker")
	}
	if !strings.Contains(m.View().Content, "Gemini") {
		t.Fatalf("provider picker missing entries:\n%s", m.View().Content)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown}) // codex -> gemini
	m = next.(Model)
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if fc.switchedProvider != "gemini" {
		t.Fatalf("expected switch to gemini, got %q", fc.switchedProvider)
	}
	if m.snap.Provider != "gemini" {
		t.Fatalf("snapshot provider not updated: %q", m.snap.Provider)
	}

	// /permissions -> auto -> enter applies.
	m = typeText(m, "/permissions")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if m.picker == nil || m.picker.kind != pickerPermissions {
		t.Fatal("expected permissions picker")
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown}) // approval -> auto
	m = next.(Model)
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if fc.permsSet != "auto" || m.permissions != "auto" {
		t.Fatalf("expected permissions auto, got %q / %q", fc.permsSet, m.permissions)
	}

	// /login -> antigravity -> enter starts async sign-in.
	m = typeText(m, "/login")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if m.picker == nil || m.picker.kind != pickerLogin {
		t.Fatal("expected login picker")
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(Model)
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if fc.loginProvider != "antigravity" {
		t.Fatalf("expected login antigravity, got %q", fc.loginProvider)
	}
}

func TestThinkingToggleStreamsReasoningText(t *testing.T) {
	m := New(Config{Client: &fakeClient{}})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	m = typeText(m, "/thinking on")
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	if !m.showThinking {
		t.Fatal("expected thinking on")
	}
	m = pushProto(t, m, protocol.NotifyStream, protocol.StreamNotification{Type: "thinking_delta", Thinking: "inspect the failing test"})
	m = pushProto(t, m, protocol.NotifyStream, protocol.StreamNotification{Type: "text_delta", Text: "done"})
	view := m.View().Content
	if !strings.Contains(view, "inspect the failing test") {
		t.Fatalf("reasoning text should be visible with /thinking on:\n%s", view)
	}

	m = typeText(m, "/thinking off")
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	m = pushProto(t, m, protocol.NotifyStream, protocol.StreamNotification{Type: "thinking_delta", Thinking: "hidden reasoning"})
	m = pushProto(t, m, protocol.NotifyStream, protocol.StreamNotification{Type: "text_delta", Text: "ok"})
	if strings.Contains(m.View().Content, "hidden reasoning") {
		t.Fatalf("reasoning text should be hidden with /thinking off:\n%s", m.View().Content)
	}
}

func TestTracePsDiffCommandsRender(t *testing.T) {
	fc := &fakeClient{}
	m := New(Config{Client: fc})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	m = next.(Model)

	m = typeText(m, "/trace")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if !strings.Contains(m.View().Content, "bash exit=0") {
		t.Fatalf("trace missing tool step:\n%s", m.View().Content)
	}

	m = typeText(m, "/ps")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if !strings.Contains(m.View().Content, "go test ./...") {
		t.Fatalf("ps missing command list:\n%s", m.View().Content)
	}
	m = typeText(m, "/ps last")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if fc.psID != "last" || !strings.Contains(m.View().Content, "0.2s") {
		t.Fatalf("ps last missing full output (id=%q):\n%s", fc.psID, m.View().Content)
	}

	m = typeText(m, "/diff")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	view := m.View().Content
	if !strings.Contains(view, "+new") || !strings.Contains(view, "main.go") {
		t.Fatalf("diff command missing rendered diff:\n%s", view)
	}
}
