package agentd

import (
	"context"
	"manifold/internal/agents"
	"manifold/internal/config"
	"manifold/internal/persistence/databases"

	"github.com/rs/zerolog/log"
)

func (a *app) initAgents(ctx context.Context) error {
	specStore := a.mgr.Agents
	if specStore == nil {
		specStore = databases.NewMemoryAgentsStore()
	}
	if err := specStore.Init(ctx); err != nil {
		return err
	}
	a.specStore = specStore
	teamStore := a.mgr.AgentTeams
	if teamStore == nil {
		teamStore = databases.NewMemoryAgentTeamsStore()
	}
	if err := teamStore.Init(ctx); err != nil {
		return err
	}
	a.teamStore = teamStore
	namedSecrets := a.mgr.NamedSecrets
	if namedSecrets == nil {
		namedSecrets = databases.NewMemoryNamedSecretsStore()
	}
	if err := namedSecrets.Init(ctx); err != nil {
		return err
	}
	a.namedSecretsStore = namedSecrets

	if err := agents.SeedStore(ctx, specStore, systemUserID, a.cfg.Agents); err != nil {
		log.Warn().Err(err).Msg("seed agents")
	}

	if list, err := specStore.List(ctx, systemUserID); err == nil {
		list = a.resolveAgentsAPIKeys(ctx, systemUserID, list)
		a.specRegistry.ReplaceFromConfigs(a.cfg.LLMClient, agents.ConfigsFromStore(list), a.httpClient, a.baseToolRegistry)
		a.specRegistry.SetPromptOverrides(promptInstructionOverrides(a.cfg))
		a.specRegistry.SetRequestInfoEnabled(config.RequestInfoEnabled(a.cfg.RequestInfoEnabled))
		a.specRegistry.SetToolDiscovery(a.currentTools().index, a.cfg.EnableTools, a.cfg.MaxDiscoveredTools)
	} else {
		log.Warn().Err(err).Msg("list agents during startup")
	}

	return nil
}

// bindAgentsToEngine applies the stored orchestrator overlay to the agent
// engine. It must run after initAgentRuntime because the overlay mutates the
// live engine; initAgents itself runs earlier so memory jobs can resolve
// their assigned agents.
func (a *app) bindAgentsToEngine(ctx context.Context) {
	a.refreshEngineSystemPrompt()
	if a.specStore == nil {
		return
	}
	if sp, ok, _ := a.specStore.GetByName(ctx, systemUserID, agents.OrchestratorName); ok {
		if err := a.configureOrchestrator(ctx, sp, false); err != nil {
			log.Warn().Err(err).Msg("failed to apply orchestrator overlay")
		}
	} else {
		a.refreshEngineSystemPrompt()
	}
}
