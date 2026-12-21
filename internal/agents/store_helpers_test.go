package agents

import (
	"context"
	"errors"
	"testing"

	"manifold/internal/config"
	"manifold/internal/persistence"

	"github.com/stretchr/testify/require"
)

type stubAgentsStore struct {
	list      []persistence.Agent
	listErr   error
	upserts   []persistence.Agent
	upsertErr error
}

func (s *stubAgentsStore) Init(context.Context) error { return nil }

func (s *stubAgentsStore) List(context.Context, int64) ([]persistence.Agent, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]persistence.Agent, len(s.list))
	copy(out, s.list)
	return out, nil
}

func (s *stubAgentsStore) ListForDisplay(ctx context.Context, userID int64) ([]persistence.Agent, error) {
	return s.List(ctx, userID)
}

func (s *stubAgentsStore) GetByName(context.Context, int64, string) (persistence.Agent, bool, error) {
	return persistence.Agent{}, false, nil
}

func (s *stubAgentsStore) GetForDisplay(ctx context.Context, userID int64, name string) (persistence.Agent, bool, error) {
	return s.GetByName(ctx, userID, name)
}

func (s *stubAgentsStore) Upsert(_ context.Context, _ int64, sp persistence.Agent) (persistence.Agent, error) {
	if s.upsertErr != nil {
		return persistence.Agent{}, s.upsertErr
	}
	s.upserts = append(s.upserts, sp)
	s.list = append(s.list, sp)
	return sp, nil
}

func (s *stubAgentsStore) Delete(context.Context, int64, string) error { return nil }

func TestConfigsFromStore(t *testing.T) {
	t.Parallel()

	list := []persistence.Agent{
		{Name: OrchestratorName},
		{
			Name:         "alpha",
			Provider:     "google",
			Description:  "desc",
			Model:        "model",
			AutoDiscover: boolPtrStore(true),
			Harness: &persistence.AgentHarness{
				Enabled:           true,
				Mode:              "workflow",
				MaxRetriesPerStep: 6,
				TerminalTools:     []string{"agent_response"},
				RequiredSteps:     []string{"search"},
				ToolPrerequisites: map[string][]persistence.AgentHarnessPrerequisite{
					"fetch": {{Tool: "search", MatchArg: "query"}},
				},
				Compact: persistence.AgentHarnessCompact{Enabled: true, KeepRecentSteps: 5, PhaseThresholds: []float64{0.5, 0.8}},
			},
		},
	}

	out := ConfigsFromStore(list)

	require.Len(t, out, 1)
	require.Equal(t, "alpha", out[0].Name)
	require.Equal(t, "google", out[0].Provider)
	require.Equal(t, "desc", out[0].Description)
	require.Equal(t, "model", out[0].Model)
	require.NotNil(t, out[0].AutoDiscover)
	require.True(t, *out[0].AutoDiscover)
	require.NotNil(t, out[0].Harness)
	require.True(t, out[0].Harness.Enabled)
	require.Equal(t, "workflow", out[0].Harness.Mode)
	require.Equal(t, 6, out[0].Harness.MaxRetriesPerStep)
	require.Equal(t, []string{"search"}, out[0].Harness.RequiredSteps)
	require.Equal(t, "query", out[0].Harness.ToolPrerequisites["fetch"][0].MatchArg)
	require.Equal(t, []float64{0.5, 0.8}, out[0].Harness.Compact.PhaseThresholds)
}

func TestSeedStore(t *testing.T) {
	t.Parallel()

	store := &stubAgentsStore{
		list: []persistence.Agent{{Name: "alpha"}},
	}
	defaults := []config.AgentConfig{
		{Name: "alpha", Provider: "openai"},
		{
			Name:        "beta",
			Provider:    "anthropic",
			Description: "seeded",
			Harness: &config.HarnessConfig{
				Enabled:       true,
				Mode:          "guarded_chat",
				TerminalTools: []string{"agent_response"},
			},
		},
		{Name: "  "},
	}

	err := SeedStore(context.Background(), store, 0, defaults)

	require.NoError(t, err)
	require.Len(t, store.upserts, 1)
	require.Equal(t, "beta", store.upserts[0].Name)
	require.Equal(t, "anthropic", store.upserts[0].Provider)
	require.Equal(t, "seeded", store.upserts[0].Description)
	require.NotNil(t, store.upserts[0].Harness)
	require.Equal(t, "guarded_chat", store.upserts[0].Harness.Mode)
}

func TestSeedStore_ListError(t *testing.T) {
	t.Parallel()

	store := &stubAgentsStore{listErr: errors.New("boom")}
	defaults := []config.AgentConfig{{Name: "alpha"}}

	err := SeedStore(context.Background(), store, 0, defaults)

	require.Error(t, err)
}

func boolPtrStore(value bool) *bool {
	v := value
	return &v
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
