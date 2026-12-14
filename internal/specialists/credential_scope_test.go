package specialists

import (
	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/persistence"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSpecialistCredentialOverrides(t *testing.T) {
	for _, provider := range []string{"local", "anthropic", "google"} {
		base := config.LLMClientConfig{Provider: provider}
		base.SetActiveBaseURL("https://original.invalid/v1")
		base.SetActiveAPIKey("primary")
		base.OpenAI.ExtraHeaders = map[string]string{"X-Provider": "primary"}
		for _, sp := range []persistence.Specialist{{BaseURL: "https://another.invalid"}, {APIKeySecret: "missing"}, {Provider: "openrouter"}} {
			cfg, _ := ApplyLLMClientOverride(base, sp)
			if cfg.ActiveAPIKey() != "" || len(cfg.OpenAI.ExtraHeaders) != 0 {
				t.Errorf("inherited primary credentials for %s override", provider)
			}
		}
		cfg, _ := ApplyLLMClientOverride(base, persistence.Specialist{Model: "override"})
		if cfg.ActiveAPIKey() != "primary" {
			t.Error("model-only edit lost primary credential")
		}
	}
}

func TestRegistryDoesNotBorrowCredentialsForDifferentEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Provider") != "" || r.Header.Get("Authorization") == "Bearer primary" {
			t.Error("specialist received primary credentials")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"a","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer srv.Close()
	base := config.LLMClientConfig{Provider: "local", OpenAI: config.OpenAIConfig{Model: "orig", APIKey: "primary", BaseURL: "https://one.invalid/v1", ExtraHeaders: map[string]string{"X-Provider": "primary"}}}
	p, m := buildProvider("local", base, config.SpecialistConfig{BaseURL: srv.URL + "/v1"}, srv.Client(), nil)
	if p == nil {
		t.Fatal("missing provider")
	}
	if _, err := p.Chat(t.Context(), []llm.Message{{Role: "user", Content: "fixture"}}, nil, m); err != nil {
		t.Fatal(err)
	}
}

func TestMissingNamedCredentialIsNotActivated(t *testing.T) {
	list := ConfigsFromStore([]persistence.Specialist{{Name: "missing", APIKeySecret: "absent"}, {Name: "ready", APIKeySecret: "present", APIKey: "fixture"}})
	if len(list) != 1 || list[0].Name != "ready" {
		t.Fatal("unexpected active specialists")
	}
}
