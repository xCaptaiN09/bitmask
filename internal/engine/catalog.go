package engine

import (
	"context"
	"runtime/debug"
	"strings"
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
			e.storeCatalog(provName, models)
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

const catalogTTL = 5 * time.Minute

func (e *Engine) storeCatalog(provName string, models []provider.ModelInfo) {
	e.catalogMu.Lock()
	e.catalogCache = models
	e.catalogProv = provName
	e.catalogAt = e.clock()
	e.catalogMu.Unlock()
}

func (e *Engine) resetCatalog() {
	e.catalogMu.Lock()
	e.catalogCache = nil
	e.catalogProv = ""
	e.catalogAt = time.Time{}
	e.catalogMu.Unlock()
}

// cachedCatalog returns the live catalog when fresh, fetching it otherwise.
func (e *Engine) cachedCatalog(ctx context.Context) ([]provider.ModelInfo, bool) {
	provName := e.prov.Name()
	e.catalogMu.Lock()
	fresh := e.catalogProv == provName && len(e.catalogCache) > 0 && e.clock().Sub(e.catalogAt) < catalogTTL
	cache := e.catalogCache
	e.catalogMu.Unlock()
	if fresh {
		return cache, true
	}
	if lister, ok := e.prov.(provider.ModelCataloger); ok {
		cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if models, err := lister.ListModels(cctx); err == nil && len(models) > 0 {
			e.storeCatalog(provName, models)
			return models, true
		}
	}
	return nil, false
}

// ListEfforts returns the reasoning levels the active model/plan supports.
// Live catalog levels win; static per-family defaults are the offline fallback.
func (e *Engine) ListEfforts(ctx context.Context) protocol.EffortsListResult {
	e.mu.Lock()
	model := e.activeModel
	current := e.effort
	provName := e.prov.Name()
	e.mu.Unlock()

	models, live := e.cachedCatalog(ctx)
	if live {
		for _, m := range models {
			if m.ID == model && len(m.Efforts) > 0 {
				levels := make([]protocol.EffortLevel, 0, len(m.Efforts))
				for _, lv := range m.Efforts {
					levels = append(levels, protocol.EffortLevel{
						ID:          lv.ID,
						Description: lv.Description,
						Default:     lv.ID == m.DefaultEffort,
					})
				}
				return protocol.EffortsListResult{Model: model, Source: "live", Current: current, Efforts: levels}
			}
		}
	}
	return protocol.EffortsListResult{
		Model:   model,
		Source:  "preset",
		Current: current,
		Efforts: staticEfforts(provName, model),
		Note:    "live catalog unavailable; showing standard levels",
	}
}

// effortAllowed accepts the static union plus any level the live plan catalog
// lists for the active model (e.g. codex "ultra"), so new plan levels work
// without a bitmask release.
func (e *Engine) effortAllowed(model, effort string) bool {
	if _, err := config.ValidateEffort(effort); err == nil {
		return true
	}
	e.catalogMu.Lock()
	defer e.catalogMu.Unlock()
	if e.catalogProv != e.prov.Name() {
		return false
	}
	for _, m := range e.catalogCache {
		if m.ID != model {
			continue
		}
		for _, lv := range m.Efforts {
			if lv.ID == effort {
				return true
			}
		}
	}
	return false
}

func staticEfforts(provName, model string) []protocol.EffortLevel {
	var ids []string
	switch provName {
	case "codex":
		ids = []string{"low", "medium", "high"}
		if strings.Contains(model, "max") {
			ids = append(ids, "xhigh")
		}
	case "openai":
		ids = []string{"minimal", "low", "medium", "high"}
	case "anthropic":
		ids = []string{"low", "medium", "high", "max"}
	default: // gemini / antigravity
		ids = []string{"low", "medium", "high", "max"}
	}
	out := make([]protocol.EffortLevel, 0, len(ids))
	for _, id := range ids {
		out = append(out, protocol.EffortLevel{ID: id, Default: id == config.DefaultEffort})
	}
	return out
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
		var efforts []protocol.EffortLevel
		for _, lv := range m.Efforts {
			efforts = append(efforts, protocol.EffortLevel{ID: lv.ID, Description: lv.Description})
		}
		out = append(out, protocol.ModelInfo{
			ID:            m.ID,
			DisplayName:   m.DisplayName,
			Description:   m.Description,
			ContextWindow: m.ContextWindow,
			DefaultEffort: m.DefaultEffort,
			Efforts:       efforts,
			Recommended:   m.Recommended,
			Available:     m.Available,
			Older:         m.Older,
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
		Permissions:     e.permissionsLevel(),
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
