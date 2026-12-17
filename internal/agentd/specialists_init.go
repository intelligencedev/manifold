package agentd

import (
	"context"
	"manifold/internal/config"
	"manifold/internal/persistence/databases"
	"manifold/internal/specialists"

	"github.com/rs/zerolog/log"
)

func (a *app) initSpecialists(ctx context.Context) error {
	specStore := a.mgr.Specialists
	if specStore == nil {
		specStore = databases.NewMemorySpecialistsStore()
	}
	if err := specStore.Init(ctx); err != nil {
		return err
	}
	a.specStore = specStore
	teamStore := a.mgr.SpecialistTeams
	if teamStore == nil {
		teamStore = databases.NewMemorySpecialistTeamsStore()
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

	if err := specialists.SeedStore(ctx, specStore, systemUserID, a.cfg.Specialists); err != nil {
		log.Warn().Err(err).Msg("seed specialists")
	}

	if list, err := specStore.List(ctx, systemUserID); err == nil {
		list = a.resolveSpecialistsAPIKeys(ctx, systemUserID, list)
		a.specRegistry.ReplaceFromConfigs(a.cfg.LLMClient, specialists.ConfigsFromStore(list), a.httpClient, a.baseToolRegistry)
		a.specRegistry.SetPromptOverrides(promptInstructionOverrides(a.cfg))
		a.specRegistry.SetRequestInfoEnabled(config.RequestInfoEnabled(a.cfg.RequestInfoEnabled))
		a.specRegistry.SetToolDiscovery(a.currentTools().index, a.cfg.EnableTools, a.cfg.MaxDiscoveredTools)
	}

	return nil
}

// bindSpecialistsToEngine applies the stored orchestrator overlay to the agent
// engine. It must run after initAgentRuntime because the overlay mutates the
// live engine; initSpecialists itself runs earlier so memory jobs can resolve
// their assigned specialists.
func (a *app) bindSpecialistsToEngine(ctx context.Context) {
	a.refreshEngineSystemPrompt()
	if a.specStore == nil {
		return
	}
	if sp, ok, _ := a.specStore.GetByName(ctx, systemUserID, specialists.OrchestratorName); ok {
		if err := a.configureOrchestrator(ctx, sp, false); err != nil {
			log.Warn().Err(err).Msg("failed to apply orchestrator overlay")
		}
	} else {
		a.refreshEngineSystemPrompt()
	}
}
