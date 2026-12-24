package agentd

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	chatpkg "manifold/internal/agentd/chat"
	"manifold/internal/llm"
	persist "manifold/internal/persistence"
	"manifold/internal/pulse"
	"manifold/internal/sandbox"
	"manifold/internal/workspaces"
)

// runPulseScope executes one scheduled agent run and returns its log summary.
func (a *app) runPulseScope(ctx context.Context, scopeID, target, projectID, prompt, taskTitle string) (string, error) {
	displayPrompt := "Pulse run"
	if strings.TrimSpace(taskTitle) != "" {
		displayPrompt += ": " + strings.TrimSpace(taskTitle)
	}
	result, err := a.executeScopedRun(ctx, chatRunRequest{
		Prompt:        prompt,
		DisplayPrompt: displayPrompt,
		SessionID:     pulseAgentSessionID(),
		RoomID:        scopeID,
		RouteTarget:   target,
		ProjectID:     projectID,
	}, target)
	if err != nil {
		return "", err
	}
	log.Info().
		Str("scope_id", scopeID).
		Str("target", target).
		Int("result_len", len(result)).
		Msg("pulse_run_processed")
	return result, nil
}

// executeScopedRun runs a prompt against a scope-bound session with no chat
// history, which is what a scheduled run needs.
func (a *app) executeScopedRun(ctx context.Context, req chatRunRequest, targetName string) (string, error) {
	request, err := a.preparePulseScopedRequest(ctx, req)
	if err != nil {
		return "", err
	}
	httpReq, checkedOutWorkspace, err := a.preparePulseHTTPRun(ctx, request)
	if err != nil {
		return "", err
	}

	owner := int64(systemUserID)
	descriptor := a.describePulseChatTarget(httpReq.Context(), request, checkedOutWorkspace, targetName, owner)
	build := descriptor.Build(httpReq.Context())
	if build.Err != nil {
		return "", build.Err
	}
	build = chatpkg.SanitizeImageGenerationBuild(build)

	runID := a.runs.create(request.Prompt).ID
	payload, err := a.executeInternalJSONChat(httpReq.Context(), chatExecutionRequest{
		RunContext:          pulseRunContext(descriptor.RunContext, request, build),
		Engine:              build.Engine,
		RunRequest:          request,
		RunID:               runID,
		CheckedOutWorkspace: checkedOutWorkspace,
	}, pulseJSONOptions(descriptor.JSON, build))
	if err != nil {
		return "", err
	}
	result, _ := payload["result"].(string)
	return result, nil
}

func (a *app) preparePulseScopedRequest(ctx context.Context, req chatRunRequest) (chatRunRequest, error) {
	request := chatRunRequest{
		Prompt:           req.Prompt,
		DisplayPrompt:    req.DisplayPrompt,
		SessionID:        req.SessionID,
		EphemeralSession: req.EphemeralSession,
		ProjectID:        req.ProjectID,
		ObjectiveID:      req.ObjectiveID,
		RoomID:           req.RoomID,
		RouteTarget:      req.RouteTarget,
		SystemPrompt:     req.SystemPrompt,
		Image:            req.Image,
		ImageSize:        req.ImageSize,
	}
	if request.ProjectID == "" && request.RoomID != "" {
		projectID, err := a.ensurePulseScopeProject(ctx, request.RoomID)
		if err != nil {
			return request, fmt.Errorf("ensure pulse project: %w", err)
		}
		request.ProjectID = projectID
	}
	return request, nil
}

func (a *app) preparePulseHTTPRun(ctx context.Context, request chatRunRequest) (*http.Request, *workspaces.Workspace, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "/pulse-run", nil)
	if err != nil {
		return nil, nil, err
	}
	httpReq, checkedOutWorkspace, statusCode, err := a.prepareChatRunRequest(httpReq, nil, request)
	if err != nil {
		return nil, nil, fmt.Errorf("prepare pulse chat request (status=%d): %w", statusCode, err)
	}
	if _, err := ensurePulseChatSession(httpReq.Context(), a.chatStore, request.RoomID, request.SessionID); err != nil {
		return nil, nil, fmt.Errorf("ensure pulse chat session: %w", err)
	}
	return httpReq, checkedOutWorkspace, nil
}

func (a *app) describePulseChatTarget(ctx context.Context, request chatRunRequest, workspace *workspaces.Workspace, targetName string, owner int64) chatTargetDescriptor {
	target := chatDispatchTarget{}
	if targetName != "" {
		target.AgentName = targetName
	}
	descriptor, ok := a.describeChatTarget(chatTargetDescribeRequest{
		Target:               target,
		SessionID:            request.SessionID,
		ProjectID:            request.ProjectID,
		ObjectiveID:          request.ObjectiveID,
		SystemPromptOverride: request.SystemPrompt,
		Owner:                owner,
		MemorySettings:       chatMemorySettingsFromRunRequest(request),
	})
	if !ok {
		descriptor = a.promptOrchestratorDescriptor(ctx, owner, request, workspace)
	}
	if descriptor.RunContext == nil {
		descriptor.RunContext = llm.WithUserID(ctx, owner)
	}
	return descriptor
}

func pulseRunContext(runCtx context.Context, request chatRunRequest, build chatpkg.BuildResult) context.Context {
	if request.ObjectiveID != "" {
		runCtx = sandbox.WithObjectiveID(runCtx, request.ObjectiveID)
	}
	return applyBuildImagePrompt(runCtx, build)
}

func pulseJSONOptions(jsonOpts chatJSONOptions, build chatpkg.BuildResult) chatJSONOptions {
	jsonOpts.SkipTranscript = true
	if jsonOpts.StoreModel == "" {
		jsonOpts.StoreModel = build.ModelLabel
	}
	return jsonOpts
}

func ensurePulseChatSession(ctx context.Context, store persist.ChatStore, _ string, sessionID string) (persist.ChatSession, error) {
	if store == nil {
		return persist.ChatSession{}, fmt.Errorf("pulse chat store unavailable")
	}
	sess, err := store.EnsureSessionKind(ctx, nil, sessionID, pulseAgentSessionName, persist.ChatSessionKindPulse)
	if err != nil {
		return sess, err
	}
	if sess.Name != pulseAgentSessionName {
		sess, err = store.RenameSession(ctx, nil, sessionID, pulseAgentSessionName)
		if err != nil {
			return sess, err
		}
	}
	if !sess.Pinned {
		return store.SetSessionPinned(ctx, nil, sessionID, true)
	}
	return sess, nil
}

const pulseAgentSessionName = "Pulse Agent"

func pulseAgentSessionID() string {
	return pulseSessionID(pulse.LocalRoomID)
}

// pulseSessionID derives a stable session identifier for a pulse scope.
func pulseSessionID(scopeID string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("pulse:"+scopeID)).String()
}
