package agentd

import (
	chatpkg "manifold/internal/agentd/chat"
	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/tools"
	tooldiscovery "manifold/internal/tools/discovery"
	inputrequesttool "manifold/internal/tools/inputrequest"
)

type chatEngineBuildResult = chatpkg.BuildResult

type chatEngineBuildRequest = chatpkg.BuildRequest

func sanitizeImageGenerationBuild(build chatEngineBuildResult) chatEngineBuildResult {
	return chatpkg.SanitizeImageGenerationBuild(build)
}

func (a *app) resolveRequestInfoEnabled(requestInfoEnabled *bool) bool {
	if requestInfoEnabled != nil {
		return *requestInfoEnabled
	}
	return config.RequestInfoEnabled(a.cfg.RequestInfoEnabled)
}

func (a *app) chatSummaryContextSize(configured int, model string) int {
	return llm.ResolveContextWindow(model, firstPositiveInt(configured, a.cfg.Summary.ContextWindowTokens, a.cfg.SummaryContextWindowTokens))
}

func (a *app) chatToolRegistry(enableTools bool, allowTools []string, _ *bool, requestInfoEnabled *bool) tools.Registry {
	return agentToolRegistry(a.baseToolRegistry, a.toolIndex, enableTools, allowTools, a.cfg.MaxDiscoveredTools, a.resolveRequestInfoEnabled(requestInfoEnabled))
}

// Startup, Settings reload and individual chats must enforce the same view.
// Discovery is available whenever the run has tools and a search index.
func agentToolRegistry(base tools.Registry, index *tooldiscovery.ToolIndex, enabled bool, allowed []string, maxDiscovered int, requestInfo bool) tools.Registry {
	var reg tools.Registry
	if enabled && index != nil {
		reg = tooldiscovery.NewDiscoverableRegistry(base, index, allowed, maxDiscovered)
	} else {
		reg = tools.ApplyTopLevelPolicy(base, enabled, allowed)
	}
	return withChatInputRequestTool(reg, enabled && requestInfo)
}

func withChatInputRequestTool(reg tools.Registry, enabled bool) tools.Registry {
	if !enabled {
		return reg
	}
	if reg == nil {
		reg = tools.NewRegistry()
	}
	return tools.NewOverlayRegistry(reg, inputrequesttool.New())
}
