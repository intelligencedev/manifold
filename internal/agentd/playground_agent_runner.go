package agentd

import (
	"context"
	"fmt"
	"strings"
	"time"

	chatpkg "manifold/internal/agentd/chat"
	"manifold/internal/agents"
	"manifold/internal/playground"
	"manifold/internal/playground/experiment"
	"manifold/internal/playground/provider"
	"manifold/internal/playground/worker"
	"manifold/internal/sandbox"
	"manifold/internal/workspaces"
)

type playgroundAgentRunner struct {
	app      *app
	fallback worker.TaskRunner
}

func newPlaygroundAgentRunner(app *app, fallback worker.TaskRunner) *playgroundAgentRunner {
	return &playgroundAgentRunner{app: app, fallback: fallback}
}

func (r *playgroundAgentRunner) ValidateAgent(ctx context.Context, ownerID int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if r == nil || r.app == nil || r.app.specStore == nil {
		return playground.ErrAgentRunnerUnavailable
	}
	if strings.EqualFold(name, agents.OrchestratorName) {
		return fmt.Errorf("%w: %s", playground.ErrAgentNotFound, name)
	}
	sp, ok, err := r.app.getAgentForUser(ctx, ownerID, name)
	if err != nil {
		return fmt.Errorf("validate playground agent %q: %w", name, err)
	}
	if !ok {
		return fmt.Errorf("%w: %s", playground.ErrAgentNotFound, name)
	}
	if sp.Paused {
		return fmt.Errorf("%w: %s", playground.ErrAgentPaused, name)
	}
	return nil
}

func (r *playgroundAgentRunner) RunTask(ctx context.Context, task worker.Task, prompt worker.Prompt) (provider.Response, error) {
	execution := experiment.NormalizeExecution(task.Execution)
	if execution == nil {
		if r == nil || r.fallback == nil {
			return provider.Response{}, playground.ErrAgentRunnerUnavailable
		}
		return r.fallback.RunTask(ctx, task, prompt)
	}

	ownerID := systemUserID
	if err := r.ValidateAgent(ctx, ownerID, execution.AgentName); err != nil {
		return provider.Response{}, err
	}

	sessionID := playgroundTaskSessionID(task)
	runCtx, workspace, err := r.prepareTaskContext(ctx, ownerID, task, sessionID)
	if err != nil {
		return provider.Response{}, err
	}
	if workspace != nil {
		defer r.app.commitWorkspace(runCtx, workspace)
	}

	build := r.app.chatDeps().BuildAgent(runCtx, chatpkg.BuildRequest{
		Name:           execution.AgentName,
		SessionID:      sessionID,
		ProjectID:      task.ProjectID,
		Owner:          ownerID,
		MemorySettings: defaultChatMemoryRunSettings(),
	})
	if build.Err != nil {
		return provider.Response{}, build.Err
	}
	build = chatpkg.SanitizeImageGenerationBuild(build)
	if build.Engine == nil {
		return provider.Response{}, fmt.Errorf("playground agent %q did not produce an engine", execution.AgentName)
	}
	configureFleetCallbacks(r.app, build.Engine, fleetCallbackRequest{
		RunID:     task.RunID,
		SessionID: sessionID,
		ProjectID: task.ProjectID,
		UserID:    &ownerID,
	})

	runCtx, cancel, timeout := withMaybeTimeout(runCtx, r.app.cfg.AgentRunTimeoutSeconds)
	_ = timeout
	defer cancel()

	runCtx, tokens := provider.MeterTokens(runCtx)
	started := time.Now()
	output, err := build.Engine.Run(runCtx, prompt.String(), nil)
	if err != nil {
		return provider.Response{}, err
	}
	return provider.Response{
		Output:       output,
		Tokens:       tokens(),
		Latency:      time.Since(started),
		ProviderName: "agent:" + execution.AgentName,
		Model:        build.Engine.Model,
	}, nil
}

func (r *playgroundAgentRunner) prepareTaskContext(ctx context.Context, ownerID int64, task worker.Task, sessionID string) (context.Context, *workspaces.Workspace, error) {
	runCtx := sandbox.WithSessionID(ctx, sessionID)
	projectID := strings.TrimSpace(task.ProjectID)
	if projectID == "" {
		return runCtx, nil, nil
	}
	if r == nil || r.app == nil || r.app.workspaceManager == nil {
		return runCtx, nil, fmt.Errorf("workspace manager unavailable for playground project %q", projectID)
	}
	workspace, err := r.app.workspaceManager.Checkout(runCtx, ownerID, projectID, sessionID)
	if err != nil {
		return runCtx, nil, err
	}
	if strings.TrimSpace(workspace.BaseDir) != "" {
		runCtx = sandbox.WithAuthorizedRoot(runCtx, workspace.BaseDir)
		runCtx = sandbox.WithProjectID(runCtx, projectID)
	}
	return runCtx, &workspace, nil
}

func playgroundTaskSessionID(task worker.Task) string {
	return fmt.Sprintf("playground:%s:%s:%s", task.RunID, task.Row.ID, task.Variant.ID)
}
