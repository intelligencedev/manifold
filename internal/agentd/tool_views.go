package agentd

import (
	"manifold/internal/config"
	"manifold/internal/tools"
	tooldiscovery "manifold/internal/tools/discovery"
)

// toolViews is one published generation of the shared tool views. It is
// never modified after publication; readers load it once per run.
type toolViews struct {
	index    *tooldiscovery.ToolIndex
	registry tools.Registry
}

// currentTools returns the latest published views. The zero value means
// none were published yet.
func (a *app) currentTools() toolViews {
	if v := a.views.Load(); v != nil {
		return *v
	}
	return toolViews{}
}

// setToolViews publishes views assembled elsewhere, such as at startup.
func (a *app) setToolViews(index *tooldiscovery.ToolIndex, registry tools.Registry) {
	a.viewsMu.Lock()
	defer a.viewsMu.Unlock()
	a.views.Store(&toolViews{index: index, registry: registry})
}

// publishToolViews rebuilds the orchestrator view over index, or over the
// current index when index is nil, and publishes both together.
func (a *app) publishToolViews(index *tooldiscovery.ToolIndex) toolViews {
	a.viewsMu.Lock()
	defer a.viewsMu.Unlock()
	if index == nil {
		index = a.currentTools().index
	}
	next := toolViews{
		index:    index,
		registry: agentToolRegistry(a.baseToolRegistry, index, a.cfg.EnableTools, a.cfg.ToolAllowList, a.cfg.MaxDiscoveredTools, config.RequestInfoEnabled(a.cfg.RequestInfoEnabled)),
	}
	a.views.Store(&next)
	return next
}
