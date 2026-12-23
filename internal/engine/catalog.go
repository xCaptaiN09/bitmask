package engine

import (
	"context"
	"runtime/debug"
	"time"

	bitmaskauth "github.com/xCaptaiN09/bitmask/internal/auth"
	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
)

// ListModels returns the models the active provider/plan can use. It prefers
// the provider's live catalog and falls back to static preset lists offline.
func (e *Engine) ListModels(ctx context.Context) protocol.ModelsListResult {
	provName := e.prov.Name()
	if lister, ok := e.prov.(provider.ModelCataloger); ok {
		cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if models, err := lister.ListModels(cctx); err == nil && len(models) > 0 {
			return protocol.ModelsListResult{
				Provider: provName,
				Source:   "live",
				Models:   toProtocolModels(models),
			}
		} else if err != nil {
			return presetModelsResult(provName, e.cfg, "live catalog unavailable: "+err.Error())
		}
	}
	return presetModelsResult(provName, e.cfg, "")
}

func presetModelsResult(provName string, cfg config.Config, note string) protocol.ModelsListResult {
	ids := config.ModelsFor(cfg)
	models := make([]protocol.ModelInfo, 0, len(ids))
	for _, id := range ids {
		caps := provider.LookupModelCaps(provName, id)
		models = append(models, protocol.ModelInfo{
			ID: id, DisplayName: id, Available: true, QuotaFraction: -1,
			ContextWindow: caps.ContextWindow,
		})
	}
	return protocol.ModelsListResult{Provider: provName, Source: "preset", Models: models, Note: note}
}

func toProtocolModels(in []provider.ModelInfo) []protocol.ModelInfo {
	out := make([]protocol.ModelInfo, 0, len(in))
	for _, m := range in {
		out = append(out, protocol.ModelInfo{
			ID:            m.ID,
			DisplayName:   m.DisplayName,
			Description:   m.Description,
			ContextWindow: m.ContextWindow,
			DefaultEffort: m.DefaultEffort,
			Recommended:   m.Recommended,
			Available:     m.Available,
			QuotaFraction: m.QuotaFraction,
			QuotaReset:    m.QuotaReset,
			LockedNote:    m.LockedNote,
		})
	}
	return out
}

// Status assembles the /status payload: session snapshot plus account, plan,
// and safety configuration. Local-only; no provider calls.
func (e *Engine) Status() protocol.StatusResult {
	e.mu.Lock()
	snap := e.snapshotLocked()
	sandboxMode := e.cfg.Sandbox
	if e.registry != nil {
		sandboxMode = e.registry.Sandbox()
	}
	ckptCount := 0
	if e.ckpt != nil {
		if entries, err := e.ckpt.List(e.sessionID); err == nil {
			ckptCount = len(entries)
		}
	}
	mcpTools := 0
	if e.mcpMgr != nil {
		mcpTools = len(e.mcpMgr.Tools())
	}
	cfg := e.cfg
	e.mu.Unlock()

	authMethod := "none"
	if cfg.APIKey != "" || cfg.APIKeyEnv != "" {
		authMethod = "api_key"
	}
	acct := bitmaskauth.Describe(cfg.Provider)
	if acct.LoggedIn {
		authMethod = "oauth"
	}

	return protocol.StatusResult{
		Snapshot:        snap,
		Provider:        cfg.Provider,
		BaseURL:         cfg.BaseURL,
		AuthMethod:      authMethod,
		AccountEmail:    acct.Email,
		Plan:            acct.PlanLabel(cfg.Provider),
		PlanUntil:       acct.Until,
		ProjectID:       acct.Project,
		Sandbox:         sandboxMode,
		Checkpoints:     cfg.Checkpoints,
		CheckpointCount: ckptCount,
		CachedApprovals: len(e.ListApprovals()),
		Keepalive:       cfg.Keepalive,
		VerifyCommand:   cfg.VerifyCommand,
		MCPTools:        mcpTools,
		ConfigPath:      cfg.ConfigPath,
		Version:         buildVersion(),
	}
}

func buildVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}