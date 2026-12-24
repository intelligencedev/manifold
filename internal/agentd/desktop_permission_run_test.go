package agentd

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/agent/memory"
	"manifold/internal/agents"
	"manifold/internal/computeruse/controller"
	"manifold/internal/config"
	"manifold/internal/durable"
	"manifold/internal/llm"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/testhelpers"
	"manifold/internal/tools"
)

// offeredTools is a model that notes the tools it could have called.
type offeredTools struct {
	testhelpers.FakeProvider
	names []string
}

func (p *offeredTools) ChatStream(ctx context.Context, msgs []llm.Message, schemas []llm.ToolSchema, model string, h llm.StreamHandler) error {
	for _, schema := range schemas {
		p.names = append(p.names, schema.Name)
	}
	return p.FakeProvider.ChatStream(ctx, msgs, schemas, model, h)
}

// A message goes through the real route and queue. The model is offered the
// tool only if the switch is on when it is sent and still on when it runs.
func TestQueuedChatOffersDesktopOnlyWhileAllowed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name             string
		sent, runs, want bool
	}{
		{"allowed", true, true, true},
		{"not allowed", false, false, false},
		{"turned off while it waits", true, false, false},
		{"turned on after it was sent", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			provider := &offeredTools{FakeProvider: testhelpers.FakeProvider{StreamDeltas: []string{"done"}}}
			base := tools.NewRegistry()
			chats := newPromptHandlerChatStore()
			specs := databases.NewMemoryAgentsStore()
			require.NoError(t, specs.Init(t.Context()))
			allow := func(on bool) {
				_, err := specs.Upsert(t.Context(), systemUserID, persist.Agent{Name: agents.OrchestratorName, DesktopControl: on})
				require.NoError(t, err)
			}
			store, registry := durable.NewMemoryStore(), durable.NewRegistry()
			client := durable.NewClient(store)
			a := &app{
				cfg: &config.Config{Workdir: t.TempDir(), EnableTools: true, MaxSteps: 2,
					LLMClient: config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "test", Model: "m"}}},
				llm:              provider,
				baseToolRegistry: base,
				specStore:        specs,
				specRegistry:     agents.NewRegistry(config.LLMClientConfig{}, nil, nil, base),
				engine:           &agent.Engine{LLM: provider, Tools: base, MaxSteps: 2, System: "system", Model: "m"},
				chatStore:        chats,
				chatMemory:       memory.NewManager(chats, provider, memory.Config{}),
				runs:             newRunStore(),
				durableStore:     store,
				durableClient:    client,
				durableRegistry:  registry,
			}
			a.desktopControl.current.Store(&controller.Desktop{})
			a.registerDurableHandlers()
			worker := durable.NewWorker(store, client, registry, durable.WorkerOptions{WorkerID: "test", Lease: time.Minute, PollInterval: 10 * time.Millisecond})

			allow(tc.sent)
			response := routeCall(desktopRouter(t, a), http.MethodPost, "/api/chat/runs", `{"prompt":"open Calculator","session_id":"s"}`)
			require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
			allow(tc.runs)
			require.NoError(t, worker.RunOnce(t.Context()))
			require.Equal(t, tc.want, slices.Contains(provider.names, "desktop_control"), provider.names)
			require.Len(t, chats.messages[normalizeClientChatSessionID("s")], 2, "the model answered")
		})
	}
}
