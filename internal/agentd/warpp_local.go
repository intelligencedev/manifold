package agentd

import (
	"context"
	"sync"

	"manifold/internal/warpp"
)

// Local runs survive the request that submits them, but never app shutdown.
type localWorkflows struct {
	mu      sync.Mutex
	closing bool
	cancel  map[string]context.CancelFunc
	runs    sync.WaitGroup
}

func (a *app) startLocalWorkflow(ctx context.Context, userID int64, doc warpp.Document, input map[string]any) string {
	local := &a.localWorkflows
	local.mu.Lock()
	defer local.mu.Unlock()
	if local.closing {
		return ""
	}
	if local.cancel == nil {
		local.cancel = make(map[string]context.CancelFunc)
	}
	seconds := a.cfg.WorkflowTimeoutSeconds
	if seconds <= 0 {
		seconds = a.cfg.AgentRunTimeoutSeconds
	}
	id := a.warppState().CreateRun(userID, doc.ID, input)
	run, cancel, _ := withMaybeTimeout(context.WithoutCancel(ctx), seconds)
	local.cancel[id] = cancel
	local.runs.Go(func() {
		defer cancel()
		a.executeWarppRun(run, userID, id, doc, input)
		local.mu.Lock()
		delete(local.cancel, id)
		local.mu.Unlock()
	})
	return id
}

func (local *localWorkflows) close() {
	local.mu.Lock()
	local.closing = true
	for _, cancel := range local.cancel {
		cancel()
	}
	local.mu.Unlock()
	local.runs.Wait()
}
