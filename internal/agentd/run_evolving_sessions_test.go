package agentd

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"manifold/internal/agent"
	"manifold/internal/agent/memory"
	"manifold/internal/llm"

	"github.com/stretchr/testify/require"
)

type stubLLMProvider struct{}

func (stubLLMProvider) Chat(context.Context, []llm.Message, []llm.ToolSchema, string) (llm.Message, error) {
	return llm.Message{}, nil
}

func (stubLLMProvider) ChatStream(context.Context, []llm.Message, []llm.ToolSchema, string, llm.StreamHandler) error {
	return nil
}

func TestCleanupExpiredEvolvingSessionsRemovesExpiredEntries(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	a := &app{
		evolvingSessionTTL: time.Minute,
		userEvolving: map[int64]map[string]*memory.EvolvingMemory{
			7: {"old": memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{})},
		},
		evolvingLastUsed: map[int64]map[string]time.Time{
			7: {"old": now.Add(-2 * time.Minute)},
		},
	}

	removed := a.cleanupExpiredEvolvingSessions(now)
	if removed != 1 {
		t.Fatalf("expected 1 removed session, got %d", removed)
	}
	if sessions := a.userEvolving[7]; len(sessions) != 0 {
		t.Fatalf("expected expired session to be removed, got %#v", sessions)
	}
	if sessions := a.evolvingLastUsed[7]; len(sessions) != 0 {
		t.Fatalf("expected last-used entry to be removed, got %#v", sessions)
	}
}

func TestGetOrCreateEvolvingMemoryForSessionUpdatesLastUsed(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC().Add(-10 * time.Minute)
	a := &app{
		evolvingCfg: memory.EvolvingMemoryConfig{LLM: stubLLMProvider{}},
		userEvolving: map[int64]map[string]*memory.EvolvingMemory{
			7: {"sess": memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{})},
		},
		evolvingLastUsed: map[int64]map[string]time.Time{
			7: {"sess": now},
		},
	}

	em := a.getOrCreateEvolvingMemoryForSession(7, "sess")
	if em == nil {
		t.Fatal("expected existing evolving memory to be returned")
	}
	updated := a.evolvingLastUsed[7]["sess"]
	if !updated.After(now) {
		t.Fatalf("expected last-used timestamp to be refreshed, got %v <= %v", updated, now)
	}
}

type sessionLifecycleStore struct {
	starts atomic.Int32
}

func (s *sessionLifecycleStore) Load(context.Context, int64, string) ([]*memory.MemoryEntry, error) {
	return nil, nil
}
func (s *sessionLifecycleStore) Save(context.Context, int64, string, []*memory.MemoryEntry) error {
	return nil
}
func (s *sessionLifecycleStore) DeleteExpired(ctx context.Context, _ time.Time) (int64, error) {
	s.starts.Add(1)
	<-ctx.Done()
	return 0, ctx.Err()
}
func TestEvolvingSessionsShareStoreJanitor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := new(sessionLifecycleStore)
		a := &app{engine: &agent.Engine{}, evolvingCfg: memory.EvolvingMemoryConfig{LLM: stubLLMProvider{}, Store: store, JanitorInterval: time.Second}}
		a.engine.EvolvingMemory = memory.NewEvolvingMemory(a.evolvingCfg)
		a.getOrCreateEvolvingMemoryForSession(1, "a")
		a.getOrCreateEvolvingMemoryForSession(1, "b")
		time.Sleep(2 * time.Second)
		synctest.Wait()
		a.close()
		require.Equal(t, int32(1), store.starts.Load())
		time.Sleep(time.Minute)
		require.Equal(t, int32(1), store.starts.Load())
	})
}

func TestEvictionKeepsPendingEpisodeVisible(t *testing.T) {
	a := &app{engine: &agent.Engine{}, evolvingSessionTTL: time.Hour, evolvingCfg: memory.EvolvingMemoryConfig{LLM: stubLLMProvider{}}}
	root := memory.NewEvolvingMemory(a.evolvingCfg)
	a.engine.EvolvingMemory = root
	defer root.Close()
	session := a.getOrCreateEvolvingMemoryForSession(1, "active")
	require.True(t, session.StartEpisode(t.Context(), func(ctx context.Context) { <-ctx.Done() }))
	now := time.Now().Add(2 * time.Hour)
	require.Zero(t, a.cleanupExpiredEvolvingSessions(now))
	require.Same(t, session, a.getOrCreateEvolvingMemoryForSession(1, "active"))
	a.close()
	require.Equal(t, 1, a.cleanupExpiredEvolvingSessions(now))
}

type sessionOverrideProvider struct {
	stubLLMProvider
	prompt string
}

func (p *sessionOverrideProvider) Chat(_ context.Context, messages []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	p.prompt = messages[0].Content
	return llm.Message{Content: `{"action":"ACT","content":"done"}`}, nil
}
func TestSessionReMemPromptAndOptOut(t *testing.T) {
	provider := new(sessionOverrideProvider)
	a := &app{engine: &agent.Engine{ReMemEnabled: true}, evolvingCfg: memory.EvolvingMemoryConfig{LLM: provider}, evolvingSystemPrompt: "fixture-specific prompt"}
	a.engine.EvolvingMemory = memory.NewEvolvingMemory(a.evolvingCfg)
	defer a.close()
	engine := &agent.Engine{}
	session := a.attachSessionEvolvingMemory(engine, 0, "one", true)
	require.NotNil(t, session)
	result, _, err := engine.ReMemController.Execute(t.Context(), "fixture", nil)
	require.NoError(t, err)
	require.Equal(t, "done", result)
	require.Equal(t, a.evolvingSystemPrompt, provider.prompt)
	require.Nil(t, a.attachSessionEvolvingMemory(engine, 0, "one", false))
	require.Nil(t, engine.ReMemController)
	require.Same(t, session, a.attachSessionEvolvingMemory(engine, 0, "one", true))
	require.NotSame(t, session, a.attachSessionEvolvingMemory(engine, 0, "two", true))
}
