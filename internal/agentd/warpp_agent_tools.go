package agentd

import (
	"context"

	"manifold/internal/tools"
	"manifold/internal/warpp"
)

func (a *app) warppToolRegistry() tools.Registry {
	if a.baseToolRegistry != nil {
		return a.baseToolRegistry
	}
	return a.currentTools().registry
}

func (a *app) ExecuteWarppSync(ctx context.Context, userID int64, workflowID string, input map[string]any) (map[string]any, error) {
	return a.warppService().ExecuteSync(ctx, userID, workflowID, input)
}

func (a *app) publishedWorkflowManifests(ctx context.Context, userID int64) []warpp.Manifest {
	return a.warppService().PublishedWorkflowManifests(ctx, userID)
}

func (a *app) checkSubflowCycles(ctx context.Context, userID int64, doc warpp.Document) []warpp.Diagnostic {
	return a.warppService().CheckSubflowCycles(ctx, userID, doc)
}

func (a *app) syncPublishedWorkflowTools(ctx context.Context) {
	reg := a.warppToolRegistry()
	if reg == nil {
		return
	}
	a.warppToolMu.Lock()
	a.warppPublishedToolNames = a.warppService().SyncPublishedWorkflowTools(ctx, systemUserID, reg, a.warppPublishedToolNames)
	a.warppToolMu.Unlock()
	// Search and the active tool set read the discovery index, which was
	// built before these tools changed.
	a.refreshToolDiscoveryIndex()
}

func (a *app) registerWarppAgentTools() {
	reg := a.warppToolRegistry()
	if reg == nil {
		return
	}
	a.warppService().RegisterAuthoringTools(reg)
}
