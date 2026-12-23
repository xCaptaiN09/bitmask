package engine_test

import (
	"context"
	"testing"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// catalogProvider is a fakeProvider that also implements ModelCataloger.
type catalogProvider struct {
	fakeProvider
	models []provider.ModelInfo
	err    error
}

func (c *catalogProvider) ListModels(context.Context) ([]provider.ModelInfo, error) {
	return c.models, c.err
}

func TestModelsListLiveCatalogAndPresetFallback(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{
		Provider: "codex", Model: "gpt-6-astra", Mode: session.ModeGuided,
		Effort: "medium", SessionsDir: dir + "/sessions", WorkDir: dir,
	}
	live := &catalogProvider{
		fakeProvider: fakeProvider{name: "codex"},
		models: []provider.ModelInfo{
			{ID: "gpt-6-astra", DisplayName: "GPT-6-Astra", ContextWindow: 272000, Available: true, QuotaFraction: -1},
		},
	}
	client, _, _, cleanup := startPipeHarness(t, cfg, live)
	res, err := client.ListModels(context.Background())
	cleanup()
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if res.Source != "live" || len(res.Models) != 1 || res.Models[0].ID != "gpt-6-astra" {
		t.Fatalf("expected live catalog, got %+v", res)
	}

	// Failing catalog falls back to the static preset list with a note.
	broken := &catalogProvider{fakeProvider: fakeProvider{name: "codex"}, err: context.DeadlineExceeded}
	client2, _, _, cleanup2 := startPipeHarness(t, cfg, broken)
	res2, err := client2.ListModels(context.Background())
	cleanup2()
	if err != nil {
		t.Fatalf("ListModels fallback: %v", err)
	}
	if res2.Source != "preset" || res2.Note == "" || len(res2.Models) == 0 || res2.Models[0].ID != "gpt-6-astra" {
		t.Fatalf("expected preset fallback with note, got %+v", res2)
	}

	// Provider without a catalog also uses presets.
	plain := &fakeProvider{name: "codex"}
	client3, _, _, cleanup3 := startPipeHarness(t, cfg, plain)
	res3, err := client3.ListModels(context.Background())
	cleanup3()
	if err != nil {
		t.Fatalf("ListModels plain: %v", err)
	}
	if res3.Source != "preset" || len(res3.Models) == 0 {
		t.Fatalf("expected preset list, got %+v", res3)
	}
}

func TestStatusReportsSessionAndSafety(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{
		Provider: "anthropic", Model: "claude-sonnet-5-5", Mode: session.ModeGuided,
		Effort: "medium", SessionsDir: dir + "/sessions", WorkDir: dir,
		Sandbox: "workspace-write", Checkpoints: false, APIKey: "sk-test",
	}
	prov := &fakeProvider{name: "anthropic", fn: func(context.Context, int, provider.StreamRequest, func(provider.StreamEvent) error) (provider.StreamResult, error) {
		return provider.StreamResult{Model: "claude-sonnet-5-5"}, nil
	}}
	client, _, _, cleanup := startPipeHarness(t, cfg, prov)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.StartSession(ctx, protocol.SessionStartParams{RepoPath: dir}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	st, err := client.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Provider != "anthropic" || st.AuthMethod != "api_key" || st.Sandbox != "workspace-write" {
		t.Fatalf("bad status: %+v", st)
	}
	if st.Snapshot.Model != "claude-sonnet-5-5" || st.Snapshot.SessionID == "" {
		t.Fatalf("bad snapshot in status: %+v", st.Snapshot)
	}
}