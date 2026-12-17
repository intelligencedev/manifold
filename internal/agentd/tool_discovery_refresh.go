package agentd

import (
	"github.com/rs/zerolog/log"

	"manifold/internal/specialists"
	agenttools "manifold/internal/tools/agents"
	tooldiscovery "manifold/internal/tools/discovery"
)

func (a *app) refreshToolDiscoveryIndex() {
	if a == nil || a.baseToolRegistry == nil {
		return
	}
	index := tooldiscovery.NewToolIndex(a.baseToolRegistry.Schemas())
	if a.cfg == nil {
		a.setToolViews(index, a.currentTools().registry)
		return
	}

	views := a.publishToolViews(index)
	// cloneEngine copies the base engine under settingsMu.
	a.settingsMu.Lock()
	if a.engine != nil {
		a.engine.Tools = views.registry
		if d, ok := a.engine.Delegator.(*agenttools.Delegator); ok {
			d.SetRegistry(views.registry)
		}
	}
	a.settingsMu.Unlock()

	a.propagateToolDiscoveryIndexToSpecialists()
	log.Info().Int("tools", len(a.baseToolRegistry.Schemas())).Msg("tool_discovery_index_refreshed")
}

func (a *app) propagateToolDiscoveryIndexToSpecialists() {
	if a == nil || a.cfg == nil {
		return
	}
	index := a.currentTools().index
	if a.specRegistry != nil {
		a.specRegistry.SetToolDiscovery(index, a.cfg.EnableTools, a.cfg.MaxDiscoveredTools)
	}

	a.specRegMu.RLock()
	regs := make([]*specialists.Registry, 0, len(a.userSpecRegs))
	for _, reg := range a.userSpecRegs {
		if reg != nil {
			regs = append(regs, reg)
		}
	}
	a.specRegMu.RUnlock()

	for _, reg := range regs {
		reg.SetToolDiscovery(index, a.cfg.EnableTools, a.cfg.MaxDiscoveredTools)
	}
}
