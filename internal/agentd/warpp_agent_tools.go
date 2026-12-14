package agentd

import (
	"context"
	"encoding/json"

	"manifold/internal/tools"
	"manifold/internal/warpp"
)

func (a *app) warppToolRegistry() tools.Registry {
	if a.baseToolRegistry != nil {
		return a.baseToolRegistry
	}
	return a.toolRegistry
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
	defer a.warppToolMu.Unlock()
	a.warppPublishedToolNames = a.warppService().SyncPublishedWorkflowTools(ctx, systemUserID, reg, a.warppPublishedToolNames)
}

func (a *app) registerWarppAgentTools() {
	reg := a.warppToolRegistry()
	if reg == nil {
		return
	}
	a.warppService().RegisterAuthoringTools(reg)
}

type warppSaveTool struct{ app *app }

func (t *warppSaveTool) inner() tools.Tool { return t.app.warppService().SaveTool() }
func (t *warppSaveTool) Name() string      { return t.inner().Name() }
func (t *warppSaveTool) JSONSchema() map[string]any {
	return t.inner().JSONSchema()
}
func (t *warppSaveTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	return t.inner().Call(ctx, raw)
}
