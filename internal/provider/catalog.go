package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// ModelInfo describes one model offered by the active provider/plan.
type ModelInfo struct {
	ID            string
	DisplayName   string
	Description   string
	ContextWindow int
	DefaultEffort string
	Efforts       []EffortLevel // live per-model reasoning levels, nil when unknown
	Recommended   bool
	Available     bool
	Older         bool    // hidden/legacy slug still usable on the plan
	QuotaFraction float64 // -1 when unknown
	QuotaReset    string
	LockedNote    string
}

// EffortLevel is one reasoning effort the plan/model actually supports.
type EffortLevel struct {
	ID          string
	Description string
}

// ModelCataloger is implemented by providers that can list the models the
// authenticated account/plan can actually use. Callers must fall back to
// static preset lists when it is absent or returns an error.
type ModelCataloger interface {
	ListModels(ctx context.Context) ([]ModelInfo, error)
}

func catalogGet(ctx context.Context, client *http.Client, auth AuthProvider, url string, headers map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if auth != nil {
		if err := auth.Apply(ctx, req); err != nil {
			return err
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncateBody(string(raw)))
	}
	return json.Unmarshal(raw, out)
}

func truncateBody(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}

// --- Codex subscription catalog ---

type codexCatalogModel struct {
	Slug                     string `json:"slug"`
	DisplayName              string `json:"display_name"`
	Description              string `json:"description"`
	Visibility               string `json:"visibility"`
	Priority                 int    `json:"priority"`
	ContextWindow            int    `json:"context_window"`
	DefaultEffort            string `json:"default_reasoning_level"`
	SupportedReasoningLevels []struct {
		Effort      string `json:"effort"`
		Description string `json:"description"`
	} `json:"supported_reasoning_levels"`
}

type codexCatalogResponse struct {
	Models []codexCatalogModel `json:"models"`
}

// ListModels fetches the ChatGPT-account model catalog (plan-gated server-side).
func (c *CodexClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	var cat codexCatalogResponse
	url := c.baseURL + "/models?client_version=" + codexClientVersion
	err := catalogGet(ctx, c.httpClient, c.auth, url, map[string]string{
		"originator": c.originator,
		"version":    codexClientVersion,
	}, &cat)
	if err != nil {
		return nil, fmt.Errorf("codex model catalog: %w", err)
	}
	sort.Slice(cat.Models, func(i, j int) bool { return cat.Models[i].Priority < cat.Models[j].Priority })
	out := make([]ModelInfo, 0, len(cat.Models))
	for _, m := range cat.Models {
		if m.Slug == "" || m.Slug == "gpt-reserve" || m.Slug == "codex-auto-review" {
			continue
		}
		var efforts []EffortLevel
		for _, lv := range m.SupportedReasoningLevels {
			if lv.Effort != "" {
				efforts = append(efforts, EffortLevel{ID: lv.Effort, Description: lv.Description})
			}
		}
		out = append(out, ModelInfo{
			ID:            m.Slug,
			DisplayName:   m.DisplayName,
			Description:   m.Description,
			ContextWindow: m.ContextWindow,
			DefaultEffort: m.DefaultEffort,
			Efforts:       efforts,
			Available:     true,
			Older:         m.Visibility == "hide",
			QuotaFraction: -1,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("codex model catalog empty")
	}
	// Listed models first (plan priority), then legacy/hidden slugs.
	sort.SliceStable(out, func(i, j int) bool { return !out[i].Older && out[j].Older })
	for i := range out {
		if !out[i].Older {
			out[i].Recommended = true
			break
		}
	}
	return out, nil
}

// --- Antigravity / native Gemini catalog ---

type antigravityModelEntry struct {
	DisplayName string `json:"displayName"`
	Recommended bool   `json:"recommended"`
	MaxTokens   int    `json:"maxTokens"`
	QuotaInfo   struct {
		RemainingFraction float64 `json:"remainingFraction"`
		ResetTime         string  `json:"resetTime"`
	} `json:"quotaInfo"`
	TagDescription string `json:"tagDescription"`
}

type antigravityCatalogResponse struct {
	Models map[string]antigravityModelEntry `json:"models"`
}

type geminiModelEntry struct {
	Name                       string   `json:"name"`
	DisplayName                string   `json:"displayName"`
	Description                string   `json:"description"`
	InputTokenLimit            int      `json:"inputTokenLimit"`
	SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
}

type geminiCatalogResponse struct {
	Models []geminiModelEntry `json:"models"`
}

// ListModels fetches the plan's available models: Code Assist quota catalog in
// Antigravity mode, generativelanguage models.list with an API key.
func (c *GeminiClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	if c.antigravity {
		return c.listAntigravityModels(ctx)
	}
	var cat geminiCatalogResponse
	if err := catalogGet(ctx, c.httpClient, c.auth, c.baseURL+"/models?pageSize=200", nil, &cat); err != nil {
		return nil, fmt.Errorf("gemini model catalog: %w", err)
	}
	out := make([]ModelInfo, 0, len(cat.Models))
	for _, m := range cat.Models {
		ok := false
		for _, meth := range m.SupportedGenerationMethods {
			if meth == "generateContent" {
				ok = true
				break
			}
		}
		if !ok {
			continue
		}
		out = append(out, ModelInfo{
			ID:            strings.TrimPrefix(m.Name, "models/"),
			DisplayName:   m.DisplayName,
			Description:   m.Description,
			ContextWindow: m.InputTokenLimit,
			Available:     true,
			QuotaFraction: -1,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) == 0 {
		return nil, fmt.Errorf("gemini model catalog empty")
	}
	return out, nil
}

func (c *GeminiClient) listAntigravityModels(ctx context.Context) ([]ModelInfo, error) {
	if c.projectID == "" {
		return nil, fmt.Errorf("antigravity project id missing; run: bitmask login antigravity")
	}
	body := fmt.Sprintf(`{"project":%q}`, c.projectID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1internal:fetchAvailableModels", strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	if c.auth != nil {
		if err := c.auth.Apply(ctx, req); err != nil {
			return nil, err
		}
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("antigravity model catalog HTTP %d: %s", resp.StatusCode, truncateBody(string(raw)))
	}
	var cat antigravityCatalogResponse
	if err := json.Unmarshal(raw, &cat); err != nil {
		return nil, err
	}
	out := make([]ModelInfo, 0, len(cat.Models))
	for id, m := range cat.Models {
		if strings.HasPrefix(id, "tab_") || id == "" {
			continue
		}
		info := ModelInfo{
			ID:            id,
			DisplayName:   m.DisplayName,
			Description:   m.TagDescription,
			ContextWindow: m.MaxTokens,
			Recommended:   m.Recommended,
			Available:     !strings.HasSuffix(id, "-disabled"),
			QuotaFraction: m.QuotaInfo.RemainingFraction,
			QuotaReset:    m.QuotaInfo.ResetTime,
		}
		if !info.Available {
			info.LockedNote = "not in your plan"
			info.QuotaFraction = 0
		}
		if info.DisplayName == "" {
			info.DisplayName = id
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Available != out[j].Available {
			return out[i].Available
		}
		if out[i].Recommended != out[j].Recommended {
			return out[i].Recommended
		}
		return out[i].ID < out[j].ID
	})
	if len(out) == 0 {
		return nil, fmt.Errorf("antigravity model catalog empty")
	}
	return out, nil
}

// --- OpenAI-compatible /models ---

type openAIModelEntry struct {
	ID      string `json:"id"`
	OwnedBy string `json:"owned_by"`
}

type openAIModelsResponse struct {
	Data []openAIModelEntry `json:"data"`
}

// ListModels fetches GET /v1/models from the configured endpoint.
func (c *OpenAIChatClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	var cat openAIModelsResponse
	if err := catalogGet(ctx, c.httpClient, c.auth, endpointURL(c.baseURL, "/v1/models"), nil, &cat); err != nil {
		return nil, fmt.Errorf("model catalog: %w", err)
	}
	out := make([]ModelInfo, 0, len(cat.Data))
	for _, m := range cat.Data {
		if m.ID == "" {
			continue
		}
		out = append(out, ModelInfo{ID: m.ID, DisplayName: m.ID, Available: true, QuotaFraction: -1})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) == 0 {
		return nil, fmt.Errorf("model catalog empty")
	}
	return out, nil
}

// --- Anthropic /v1/models ---

type anthropicModelEntry struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type anthropicModelsResponse struct {
	Data []anthropicModelEntry `json:"data"`
}

// ListModels fetches GET /v1/models with the configured API version.
func (c *AnthropicClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	var cat anthropicModelsResponse
	if err := catalogGet(ctx, c.httpClient, c.auth, endpointURL(c.baseURL, "/v1/models"), map[string]string{
		"anthropic-version": c.apiVersion,
	}, &cat); err != nil {
		return nil, fmt.Errorf("anthropic model catalog: %w", err)
	}
	out := make([]ModelInfo, 0, len(cat.Data))
	for _, m := range cat.Data {
		if m.ID == "" {
			continue
		}
		out = append(out, ModelInfo{ID: m.ID, DisplayName: m.DisplayName, Available: true, QuotaFraction: -1})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("anthropic model catalog empty")
	}
	return out, nil
}
