package agentd

import (
	"context"

	"manifold/internal/config"
	"manifold/internal/specialists"
)

// specialistsRegistry returns the profile's specialists. The profile has one
// local owner, so the owner argument never selects another registry.
func (a *app) specialistsRegistry(context.Context, int64) (*specialists.Registry, error) {
	return a.specRegistry, nil
}

// invalidateSpecialistsCache reloads the local specialists after a store
// change.
func (a *app) invalidateSpecialistsCache(ctx context.Context) {
	if a.specRegistry == nil || a.specStore == nil {
		return
	}
	list, err := a.specStore.List(ctx, systemUserID)
	if err != nil {
		return
	}
	list = a.resolveSpecialistsAPIKeys(ctx, systemUserID, list)
	specialists.ReplaceFromStore(a.specRegistry, specialists.StoreRegistryRequest{
		Base:       a.cfg.LLMClient,
		Defaults:   a.cfg.Specialists,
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
