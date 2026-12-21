package agentd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"manifold/internal/agent"
	"manifold/internal/agents"
	"manifold/internal/config"
	"manifold/internal/persistence"
	"manifold/internal/tools"
	"manifold/internal/tools/agentcatalog"
)

type stubAgentsStore struct {
	list []persistence.Agent
}

func (s *stubAgentsStore) Init(context.Context) error                  { return nil }
func (s *stubAgentsStore) Delete(context.Context, int64, string) error { return nil }
func (s *stubAgentsStore) Upsert(context.Context, int64, persistence.Agent) (persistence.Agent, error) {
	return persistence.Agent{}, nil
}
func (s *stubAgentsStore) List(context.Context, int64) ([]persistence.Agent, error) {
	return s.list, nil
}
func (s *stubAgentsStore) ListForDisplay(ctx context.Context, userID int64) ([]persistence.Agent, error) {
	return s.List(ctx, userID)
}
func (s *stubAgentsStore) GetByName(ctx context.Context, userID int64, name string) (persistence.Agent, bool, error) {
	for _, s := range s.list {
		if strings.EqualFold(s.Name, name) {
			return s, true, nil
		}
	}
	return persistence.Agent{}, false, nil
}
func (s *stubAgentsStore) GetForDisplay(ctx context.Context, userID int64, name string) (persistence.Agent, bool, error) {
	return s.GetByName(ctx, userID, name)
}

func TestInvalidateAgentsCacheRefreshesTheCatalog(t *testing.T) {
	cfg := config.Config{
		SystemPrompt: "base prompt",
		Workdir:      ".",
		LLMClient:    config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{Model: "m"}},
	}
	baseTools := tools.NewRegistry()
	specReg := agents.NewRegistry(cfg.LLMClient, nil, nil, baseTools)

	app := &app{
		cfg:              &cfg,
		specStore:        &stubAgentsStore{list: []persistence.Agent{{ID: 41, Name: "alpha", Description: "desc", Model: "m"}}},
		specRegistry:     specReg,
		baseToolRegistry: baseTools,
		httpClient:       nil,
		engine:           &agent.Engine{},
	}

	app.invalidateAgentsCache(context.Background())

	// The catalog is what list_active_agents reads, and it must never
	// reach the prompt.
	want := []agentcatalog.Agent{{Name: "alpha", Description: "desc"}}
	if got := specReg.ActiveAgents(); !slices.Equal(got, want) {
		t.Fatalf("expected the refreshed catalog to list alpha, got %#v", got)
	}
	if got := app.engine.System; strings.Contains(got, "alpha") {
		t.Fatalf("did not expect agent catalog in system prompt, got %q", got)
	}
	if got := app.engine.UserPromptContext; strings.Contains(got, "alpha") {
		t.Fatalf("did not expect agent catalog in the user turn, got %q", got)
	}

	app.singleUser = true
	handler := app.agentDetailHandler()
	for _, tc := range []struct {
		name, body    string
		status, count int
	}{
		{"orchestrator", `{"id":41,"paused":true}`, 409, 1},
		{"alpha", `{"id":40,"paused":true}`, 409, 1},
		{"alpha", `{"id":41,"paused":true}`, 204, 0},
		{"alpha", `{"id":41,"paused":false}`, 204, 1},
	} {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequest(http.MethodPatch, "/api/agents/"+tc.name, strings.NewReader(tc.body)))
		if rr.Code != tc.status || len(specReg.ActiveAgents()) != tc.count {
			t.Fatalf("pause %s %s: got %d %s, active=%v", tc.name, tc.body, rr.Code, rr.Body.String(), specReg.ActiveAgents())
		}
	}
}

func (s *stubAgentsStore) SetPaused(_ context.Context, _ int64, name string, id int64, paused bool) (bool, error) {
	for i, sp := range s.list {
		if sp.Name == name && sp.ID == id {
			s.list[i].Paused = paused
			return true, nil
		}
	}
	return false, nil
}
