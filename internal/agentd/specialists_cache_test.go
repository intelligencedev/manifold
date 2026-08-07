package agentd

import (
	"context"
	"slices"
	"strings"
	"testing"

	"manifold/internal/agent"
	"manifold/internal/config"
	"manifold/internal/persistence"
	"manifold/internal/specialists"
	"manifold/internal/tools"
	"manifold/internal/tools/specialistcatalog"
)

type stubSpecialistsStore struct {
	list []persistence.Specialist
}

func (s *stubSpecialistsStore) Init(context.Context) error                  { return nil }
func (s *stubSpecialistsStore) Delete(context.Context, int64, string) error { return nil }
func (s *stubSpecialistsStore) Upsert(context.Context, int64, persistence.Specialist) (persistence.Specialist, error) {
	return persistence.Specialist{}, nil
}
func (s *stubSpecialistsStore) List(context.Context, int64) ([]persistence.Specialist, error) {
	return s.list, nil
}
func (s *stubSpecialistsStore) ListForDisplay(ctx context.Context, userID int64) ([]persistence.Specialist, error) {
	return s.List(ctx, userID)
}
func (s *stubSpecialistsStore) GetByName(ctx context.Context, userID int64, name string) (persistence.Specialist, bool, error) {
	for _, s := range s.list {
		if strings.EqualFold(s.Name, name) {
			return s, true, nil
		}
	}
	return persistence.Specialist{}, false, nil
}
func (s *stubSpecialistsStore) GetForDisplay(ctx context.Context, userID int64, name string) (persistence.Specialist, bool, error) {
	return s.GetByName(ctx, userID, name)
}

func TestInvalidateSpecialistsCacheRefreshesTheCatalog(t *testing.T) {
	cfg := config.Config{
		SystemPrompt: "base prompt",
		Workdir:      ".",
		Auth:         config.AuthConfig{Enabled: true},
		LLMClient:    config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{Model: "m"}},
	}
	baseTools := tools.NewRegistry()
	specReg := specialists.NewRegistry(cfg.LLMClient, nil, nil, baseTools)

	app := &app{
		cfg:              &cfg,
		specStore:        &stubSpecialistsStore{list: []persistence.Specialist{{Name: "alpha", Description: "desc", Model: "m"}}},
		specRegistry:     specReg,
		userSpecRegs:     map[int64]*specialists.Registry{systemUserID: specReg},
		baseToolRegistry: baseTools,
		httpClient:       nil,
		engine:           &agent.Engine{},
	}

	app.invalidateSpecialistsCache(context.Background(), systemUserID)

	// The catalog is what list_active_specialists reads, and it must never
	// reach the prompt.
	want := []specialistcatalog.Specialist{{Name: "alpha", Description: "desc"}}
	if got := specReg.ActiveSpecialists(); !slices.Equal(got, want) {
		t.Fatalf("expected the refreshed catalog to list alpha, got %#v", got)
	}
	if got := app.engine.System; strings.Contains(got, "alpha") {
		t.Fatalf("did not expect specialist catalog in system prompt, got %q", got)
	}
	if got := app.engine.UserPromptContext; strings.Contains(got, "alpha") {
		t.Fatalf("did not expect specialist catalog in the user turn, got %q", got)
	}
}

func TestComposeSystemPromptForUserScopesCatalog(t *testing.T) {
	cfg := config.Config{
		SystemPrompt: "base prompt",
		Workdir:      ".",
		Auth:         config.AuthConfig{Enabled: true},
		LLMClient:    config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{Model: "m"}},
	}
	baseTools := tools.NewRegistry()
	// System registry includes a system-only specialist.
	systemReg := specialists.NewRegistry(cfg.LLMClient, []config.SpecialistConfig{{Name: "sys", Description: "sys desc", Model: "m"}}, nil, baseTools)

	app := &app{
		cfg:              &cfg,
		specRegistry:     systemReg,
		userSpecRegs:     map[int64]*specialists.Registry{systemUserID: systemReg},
		baseToolRegistry: baseTools,
		httpClient:       nil,
		specStore:        &stubSpecialistsStore{list: []persistence.Specialist{{UserID: 123, Name: "user", Description: "user desc", Model: "m"}}},
	}

	// A non-system user's catalog holds their specialists and not the system
	// registry's, and no catalog reaches the prompt at all.
	prompt := app.composeSystemPromptForUser(context.Background(), 123)
	if strings.Contains(prompt, "sys desc") || strings.Contains(prompt, "user desc") {
		t.Fatalf("expected system prompt to exclude catalogs, got %q", prompt)
	}
	userReg, err := app.specialistsRegistryForUser(context.Background(), 123)
	if err != nil {
		t.Fatalf("user registry unavailable: %v", err)
	}
	want := []specialistcatalog.Specialist{{Name: "user", Description: "user desc"}}
	if got := userReg.ActiveSpecialists(); !slices.Equal(got, want) {
		t.Fatalf("expected the user-scoped catalog only, got %#v", got)
	}
}
