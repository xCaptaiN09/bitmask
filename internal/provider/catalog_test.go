package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCodexListModelsLiveCatalogWithOlder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.URL.Query().Get("client_version") == "" {
			t.Error("missing client_version")
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Error("missing bearer auth")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[
			{"slug":"gpt-5.6-luna","display_name":"GPT-5.6-Luna","visibility":"list","priority":5,"context_window":272000,"default_reasoning_level":"medium"},
			{"slug":"gpt-reserve","display_name":"GPT-Reserve","visibility":"hide","priority":1},
			{"slug":"codex-auto-review","display_name":"Codex Auto Review","visibility":"hide","priority":6},
			{"slug":"gpt-5.6-terra","display_name":"GPT-5.6-Terra","visibility":"hide","priority":4,"context_window":272000},
			{"slug":"gpt-6-astra","display_name":"GPT-6-Astra","visibility":"list","priority":2,"context_window":272000,"default_reasoning_level":"low"}
		]}`))
	}))
	defer srv.Close()

	c := NewCodexClient(CodexConfig{BaseURL: srv.URL, Auth: StaticHeaderAuth{Header: "Authorization", Value: "Bearer tok"}})
	models, err := c.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 3 || models[0].ID != "gpt-6-astra" || models[1].ID != "gpt-5.6-luna" || models[2].ID != "gpt-5.6-terra" {
		t.Fatalf("expected listed models by priority then older slugs, got %+v", models)
	}
	if models[0].ContextWindow != 272000 || models[0].DefaultEffort != "low" || !models[0].Available || !models[0].Recommended {
		t.Fatalf("bad metadata: %+v", models[0])
	}
	if !models[2].Older || !models[2].Available {
		t.Fatalf("hidden legacy slug must stay usable and marked older: %+v", models[2])
	}
}

func TestAntigravityListModelsQuotaAndLocked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1internal:fetchAvailableModels" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":{
			"gemini-3-flash":{"displayName":"Gemini 3 Flash","recommended":true,"maxTokens":1048576,"quotaInfo":{"remainingFraction":1,"resetTime":"2026-12-23T15:21:04Z"}},
			"claude-opus-5-5-disabled":{"displayName":"Claude Opus 5.5","recommended":true,"maxTokens":1000000,"quotaInfo":{"remainingFraction":0}},
			"tab_flash_lite_preview":{"displayName":"tab","maxTokens":16384}
		}}`))
	}))
	defer srv.Close()

	c := NewGeminiClient(GeminiConfig{
		BaseURL: srv.URL, Antigravity: true, ProjectID: "proj-1",
		Auth: StaticHeaderAuth{Header: "Authorization", Value: "Bearer tok"},
	})
	models, err := c.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("tab_* must be excluded, got %+v", models)
	}
	if models[0].ID != "gemini-3-flash" || !models[0].Available || models[0].QuotaFraction != 1 || models[0].QuotaReset == "" {
		t.Fatalf("available model must sort first with quota: %+v", models[0])
	}
	if models[1].ID != "claude-opus-5-5-disabled" || models[1].Available || models[1].LockedNote == "" {
		t.Fatalf("disabled model must be locked: %+v", models[1])
	}
}

func TestOpenAIListModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"z-model"},{"id":"a-model"}]}`))
	}))
	defer srv.Close()

	c := NewOpenAIChatClient(OpenAIConfig{BaseURL: srv.URL + "/v1", Auth: NoAuth{}})
	models, err := c.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 || models[0].ID != "a-model" {
		t.Fatalf("expected sorted ids, got %+v", models)
	}
}