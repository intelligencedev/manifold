package agentd

import (
	"context"

	"manifold/internal/agents"
	"manifold/internal/config"
)

// agentsRegistry returns the profile's agents. The profile has one
// local owner, so the owner argument never selects another registry.
func (a *app) agentsRegistry(context.Context, int64) (*agents.Registry, error) {
	return a.specRegistry, nil
}

// invalidateAgentsCache reloads the local agents after a store
// change.
func (a *app) invalidateAgentsCache(ctx context.Context) {
	if a.specRegistry == nil || a.specStore == nil {
		return
	}
	list, err := a.specStore.List(ctx, systemUserID)
	if err != nil {
		return
	}
	list = a.resolveAgentsAPIKeys(ctx, systemUserID, list)
	agents.ReplaceFromStore(a.specRegistry, agents.StoreRegistryRequest{
		Base:       a.cfg.LLMClient,
		Defaults:   a.cfg.Agents,
		List:       list,
		HTTPClient: a.httpClient,
		Tools:      a.baseToolRegistry,
	})
	a.specRegistry.SetMaxSteps(a.cfg.MaxSteps)
	a.specRegistry.SetToolOutputTokenLimit(a.cfg.ToolOutputTokenLimit)
	a.specRegistry.SetPromptOverrides(promptInstructionOverrides(a.cfg))
	a.specRegistry.SetRequestInfoEnabled(config.RequestInfoEnabled(a.cfg.RequestInfoEnabled))
	a.specRegistry.SetToolDiscovery(a.currentTools().index, a.cfg.EnableTools, a.cfg.MaxDiscoveredTools)
	a.refreshEngineSystemPrompt()
}
