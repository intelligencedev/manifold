package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	chatpkg "manifold/internal/agentd/chat"
	"manifold/internal/agents"
	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
)

const maxAgentTrialBytes = 4 << 20

// agentTrialRequest asks one question of an agent that need not be saved.
type agentTrialRequest struct {
	Agent     persist.Agent `json:"agent"`
	Question  string        `json:"question"`
	ProjectID string        `json:"projectId,omitempty"`
}

// agentTrialHandler runs an agent as it stands in the editor. Nothing about
// the agent is stored, no memory is read or written, and the chat the run
// needs is removed when it ends. Tools are real, so approvals still apply.
func (a *app) agentTrialHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner, ok := a.authorizeOwner(w, r)
		if !ok {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var trial agentTrialRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAgentTrialBytes)).Decode(&trial); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		trial.Question = strings.TrimSpace(trial.Question)
		if trial.Question == "" {
			http.Error(w, "question required", http.StatusBadRequest)
			return
		}
		registry, name, err := a.trialRegistry(r.Context(), owner, trial.Agent)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		off := false
		req := chatRunRequest{
			Prompt:                trial.Question,
			SessionID:             uuid.NewString(),
			ProjectID:             strings.TrimSpace(trial.ProjectID),
			EphemeralSession:      true,
			MemoryEnabled:         &off,
			EvolvingMemoryEnabled: &off,
			BeliefMemoryEnabled:   &off,
			ZeroMemEnabled:        &off,
		}
		// Its own kind keeps the short-lived chat out of the chat list.
		if _, err := a.chatStore.EnsureSessionKind(r.Context(), nil, req.SessionID, "Trial", persist.ChatSessionKindTrial); err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		// Also covers a run that never starts. Deleting twice is harmless.
		defer a.cleanupEphemeralChatSession(r.Context(), nil, req.SessionID)

		state, ok := a.prepareChatHandlerState(w, r, req)
		if !ok {
			return
		}
		deps := a.chatDeps()
		deps.AgentsRegistryForUser = func(context.Context, int64) (*agents.Registry, error) { return registry, nil }
		descriptor, _ := a.describeChatTarget(chatTargetDescribeRequest{Target: chatDispatchTarget{AgentName: name}})
		descriptor.RunContext = state.Request.Context()
		descriptor.CheckedOutWorkspace = state.CheckedOutWorkspace
		descriptor.Build = func(ctx context.Context) chatpkg.BuildResult {
			return deps.BuildAgent(ctx, chatpkg.BuildRequest{
				Name:           name,
				SessionID:      state.RunRequest.SessionID,
				ProjectID:      state.RunRequest.ProjectID,
				Owner:          owner,
				MemorySettings: chatMemorySettingsFromRunRequest(state.RunRequest),
			})
		}
		a.dispatchBuiltChatTarget(w, state.Request, descriptor.dispatch(state.RunRequest, state.UserID))
	}
}

// trialRegistry returns the saved agents with the draft in place of its saved
// version, and the name the draft runs under.
func (a *app) trialRegistry(ctx context.Context, owner int64, draft persist.Agent) (*agents.Registry, string, error) {
	draft = a.prepareAgentInput(draft)
	draft.Name = strings.TrimSpace(draft.Name)
	draft.Paused = false

	var existing persist.Agent
	if draft.Name == agents.OrchestratorName {
		existing = a.orchestratorAgent(ctx, owner)
	} else if draft.Name != "" && a.specStore != nil {
		// An agent whose key cannot be opened behaves as a new one here.
		existing, _, _ = a.specStore.GetByName(ctx, owner, draft.Name)
	}
	draft = databases.KeepAgentSecrets(existing, draft)
	draft = a.resolveAgentAPIKey(ctx, owner, draft)
	if strings.TrimSpace(draft.APIKeySecret) != "" && draft.APIKey == "" {
		return nil, "", errors.New("the chosen credential is not available")
	}

	var list []persist.Agent
	if a.specStore != nil {
		saved, err := a.specStore.List(ctx, owner)
		if err == nil {
			for _, sp := range a.resolveAgentsAPIKeys(ctx, owner, saved) {
				if sp.Name != draft.Name {
					list = append(list, sp)
				}
			}
		}
	}
	// The registry has no entry for the lead agent or for one without a name.
	switch draft.Name {
	case agents.OrchestratorName:
		draft.Name = agents.OrchestratorName + "-edited"
	case "":
		draft.Name = "new-agent"
	}
	list = append(list, draft)

	reg := agents.NewRegistryWithWorkdir(a.cfg.LLMClient, agents.ConfigsFromStore(list), a.httpClient, a.baseToolRegistry, a.cfg.Workdir)
	if a.providerAuth != nil {
		reg.SetAuthResolver(a.providerAuth)
	}
	reg.SetMaxSteps(a.cfg.MaxSteps)
	reg.SetToolOutputTokenLimit(a.cfg.ToolOutputTokenLimit)
	reg.SetPromptOverrides(promptInstructionOverrides(a.cfg))
	reg.SetRequestInfoEnabled(config.RequestInfoEnabled(a.cfg.RequestInfoEnabled))
	reg.SetSandboxMode(a.cfg.Exec.Sandbox.EffectiveMode())
	reg.SetToolDiscovery(a.currentTools().index, a.cfg.EnableTools, a.cfg.MaxDiscoveredTools)
	if _, ok := reg.Get(draft.Name); !ok {
		return nil, "", errors.New("choose a connection and a model first")
	}
	return reg, draft.Name, nil
}
