package agentd

import (
	"context"
	"net/http"
	"strings"

	"manifold/internal/agent/memory"
	chatpkg "manifold/internal/agentd/chat"
	"manifold/internal/agents"
	"manifold/internal/llm"
	persist "manifold/internal/persistence"
	"manifold/internal/sandbox"
	"manifold/internal/workspaces"

	"github.com/rs/zerolog/log"
)

func workflowLikeTimeout(workflowSeconds, fallbackSeconds int) int {
	if workflowSeconds > 0 {
		return workflowSeconds
	}
	return fallbackSeconds
}

// Dispatch carries the normalized request intact. Reconstructing it field by
// field loses per-turn options when adding another transport.
type chatTargetDispatchOptions struct {
	chatTargetDescriptor
	chatRunRequest
	UserID *int64
}

type chatTargetDescriptor struct {
	Build                func(context.Context) chatpkg.BuildResult
	NotFoundMessage      string
	InternalErrorMessage string
	IncludeSummary       bool
	RunContext           context.Context
	CheckedOutWorkspace  *workspaces.Workspace
	Stream               chatStreamOptions
	JSON                 chatJSONOptions
}

type chatTargetDescribeRequest struct {
	Target               chatDispatchTarget
	SessionID            string
	ProjectID            string
	ObjectiveID          string
	SystemPromptOverride string
	Owner                int64
	CheckedOutWorkspace  *workspaces.Workspace
	MemorySettings       chatMemoryRunSettings
}

func (a *app) describeChatTarget(req chatTargetDescribeRequest) (chatTargetDescriptor, bool) {
	if req.Target.TeamName != "" {
		teamTimeout := workflowLikeTimeout(a.cfg.WorkflowTimeoutSeconds, a.cfg.AgentRunTimeoutSeconds)
		return chatTargetDescriptor{
			Build: func(ctx context.Context) chatpkg.BuildResult {
				return a.chatDeps().BuildTeam(ctx, chatpkg.BuildRequest{
					Name:                req.Target.TeamName,
					SessionID:           req.SessionID,
					ProjectID:           req.ProjectID,
					ObjectiveID:         req.ObjectiveID,
					Owner:               req.Owner,
					CheckedOutWorkspace: req.CheckedOutWorkspace,
					MemorySettings:      req.MemorySettings,
				})
			},
			NotFoundMessage:      "team not found",
			InternalErrorMessage: "failed to load team",
			CheckedOutWorkspace:  req.CheckedOutWorkspace,
			Stream: chatStreamOptions{
				Endpoint:           "/agent/run",
				KeepAlive:          true,
				EmitThoughtSummary: true,
				EmitSummaryEvents:  true,
				StructuredErrors:   true,
				InheritImagePrompt: true,
				TimeoutSeconds:     teamTimeout,
			},
			JSON: chatJSONOptions{
				Endpoint:           "/agent/run",
				InheritImagePrompt: true,
				TimeoutSeconds:     teamTimeout,
			},
		}, true
	}

	if req.Target.AgentName != "" && !strings.EqualFold(req.Target.AgentName, agents.OrchestratorName) {
		return chatTargetDescriptor{
			Build: func(ctx context.Context) chatpkg.BuildResult {
				return a.chatDeps().BuildAgent(ctx, chatpkg.BuildRequest{
					Name:                 req.Target.AgentName,
					ChatChrome:           a.chromeBrowser,
					SystemPromptOverride: req.SystemPromptOverride,
					SessionID:            req.SessionID,
					ProjectID:            req.ProjectID,
					ObjectiveID:          req.ObjectiveID,
					Owner:                req.Owner,
					CheckedOutWorkspace:  req.CheckedOutWorkspace,
					MemorySettings:       req.MemorySettings,
				})
			},
			NotFoundMessage:      "agent not found",
			InternalErrorMessage: "agent registry unavailable",
			CheckedOutWorkspace:  req.CheckedOutWorkspace,
			Stream: chatStreamOptions{
				Endpoint:           "/agent/run",
				KeepAlive:          true,
				EmitThoughtSummary: true,
				EmitSummaryEvents:  true,
				StructuredErrors:   true,
				InheritImagePrompt: true,
			},
			JSON: chatJSONOptions{
				Endpoint:           "/agent/run",
				InheritImagePrompt: true,
			},
		}, true
	}

	return chatTargetDescriptor{}, false
}

func writeChatTargetBuildError(w http.ResponseWriter, build chatpkg.BuildResult, notFoundMessage, internalMessage string) {
	switch build.StatusCode {
	case http.StatusNotFound:
		http.Error(w, notFoundMessage, http.StatusNotFound)
	case http.StatusBadRequest:
		message := internalMessage
		if build.Err != nil {
			message = build.Err.Error()
		}
		http.Error(w, message, http.StatusBadRequest)
	default:
		statusCode := build.StatusCode
		if statusCode == 0 {
			statusCode = http.StatusInternalServerError
		}
		http.Error(w, internalMessage, statusCode)
	}
}

func (d chatTargetDescriptor) dispatch(req chatRunRequest, userID *int64) chatTargetDispatchOptions {
	return chatTargetDispatchOptions{chatTargetDescriptor: d, chatRunRequest: req, UserID: userID}
}

func (a *app) agentRunOrchestratorDescriptor(baseCtx context.Context, owner int64, req chatRunRequest, checkedOutWorkspace *workspaces.Workspace) chatTargetDescriptor {
	return chatTargetDescriptor{
		Build: func(ctx context.Context) chatpkg.BuildResult {
			return a.chatDeps().BuildOrchestrator(ctx, chatpkg.BuildRequest{
				SessionID:           req.SessionID,
				ProjectID:           req.ProjectID,
				ObjectiveID:         req.ObjectiveID,
				Owner:               owner,
				CheckedOutWorkspace: checkedOutWorkspace,
				MemorySettings:      chatMemorySettingsFromRunRequest(req),
				SkillID:             req.SkillID,
			})
		},
		InternalErrorMessage: "agent unavailable",
		IncludeSummary:       true,
		RunContext:           llm.WithUserID(baseCtx, owner),
		CheckedOutWorkspace:  checkedOutWorkspace,
		Stream: chatStreamOptions{
			Endpoint:           "/agent/run",
			KeepAlive:          true,
			EmitThoughtSummary: true,
			EmitSummaryEvents:  true,
			StructuredErrors:   true,
		},
		JSON: chatJSONOptions{Endpoint: "/agent/run"},
	}
}

func (a *app) promptOrchestratorDescriptor(baseCtx context.Context, owner int64, req chatRunRequest, checkedOutWorkspace *workspaces.Workspace) chatTargetDescriptor {
	return chatTargetDescriptor{
		Build: func(ctx context.Context) chatpkg.BuildResult {
			return a.chatDeps().BuildOrchestrator(ctx, chatpkg.BuildRequest{
				SystemPromptOverride: req.SystemPrompt,
				SessionID:            req.SessionID,
				ProjectID:            req.ProjectID,
				ObjectiveID:          req.ObjectiveID,
				Owner:                owner,
				CheckedOutWorkspace:  checkedOutWorkspace,
				MemorySettings:       chatMemorySettingsFromRunRequest(req),
				SkillID:              req.SkillID,
			})
		},
		InternalErrorMessage: "agent unavailable",
		RunContext:           llm.WithUserID(baseCtx, owner),
		CheckedOutWorkspace:  checkedOutWorkspace,
		Stream: chatStreamOptions{
			Endpoint:         "/api/prompt",
			StructuredErrors: false,
		},
		JSON: chatJSONOptions{Endpoint: "/api/prompt"},
	}
}

func (a *app) dispatchBuiltChatTarget(w http.ResponseWriter, r *http.Request, opts chatTargetDispatchOptions) bool {
	build, history, summary, ok := a.loadBuiltChatTarget(w, r, opts)
	if !ok {
		return true
	}
	run := builtChatTargetRun{
		opts:    opts,
		build:   build,
		history: history,
		summary: summary,
		runCtx:  chatTargetRunContext(opts.RunContext, r.Context(), opts.ObjectiveID, build),
	}
	if r.Header.Get("Accept") == "text/event-stream" {
		return a.dispatchStreamBuiltChatTarget(w, r, run)
	}
	return a.dispatchJSONBuiltChatTarget(w, r, run)
}

type builtChatTargetRun struct {
	opts    chatTargetDispatchOptions
	build   chatpkg.BuildResult
	history []llm.Message
	summary *memory.SummaryResult
	runCtx  context.Context
}

func (a *app) loadBuiltChatTarget(w http.ResponseWriter, r *http.Request, opts chatTargetDispatchOptions) (chatpkg.BuildResult, []llm.Message, *memory.SummaryResult, bool) {
	build := opts.Build(r.Context())
	if build.Err != nil {
		writeChatTargetBuildError(w, build, opts.NotFoundMessage, opts.InternalErrorMessage)
		return chatpkg.BuildResult{}, nil, nil, false
	}
	build = chatpkg.SanitizeImageGenerationBuild(build)

	history, summary, err := a.prepareChatHistoryForBuild(r.Context(), opts.UserID, opts.SessionID, &build, opts.Prompt, false)
	if err != nil {
		if err == persist.ErrForbidden {
			http.Error(w, "forbidden", http.StatusForbidden)
			return chatpkg.BuildResult{}, nil, nil, false
		}
		log.Error().Err(err).Str("session", opts.SessionID).Msg("load_chat_history")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return chatpkg.BuildResult{}, nil, nil, false
	}
	return build, history, summary, true
}

func chatTargetRunContext(runCtx, fallback context.Context, objectiveID string, build chatpkg.BuildResult) context.Context {
	if runCtx == nil {
		runCtx = fallback
	}
	if strings.TrimSpace(objectiveID) != "" {
		runCtx = sandbox.WithObjectiveID(runCtx, objectiveID)
	}
	return applyBuildImagePrompt(runCtx, build)
}

func (a *app) dispatchStreamBuiltChatTarget(w http.ResponseWriter, r *http.Request, run builtChatTargetRun) bool {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	prun := a.runs.create(run.opts.Prompt)
	streamOpts := run.opts.Stream
	if streamOpts.StoreModel == "" {
		streamOpts.StoreModel = run.build.ModelLabel
	}
	if run.opts.IncludeSummary {
		streamOpts.InitialSummary = run.summary
	}
	a.executeStreamChat(w, r, chatExecutionRequest{
		RunContext:          run.runCtx,
		Engine:              run.build.Engine,
		RunRequest:          run.opts.chatRunRequest,
		History:             run.history,
		RunID:               prun.ID,
		UserID:              run.opts.UserID,
		CheckedOutWorkspace: run.opts.CheckedOutWorkspace,
	}, streamOpts)
	return true
}

func (a *app) dispatchJSONBuiltChatTarget(w http.ResponseWriter, r *http.Request, run builtChatTargetRun) bool {
	prun := a.runs.create(run.opts.Prompt)
	jsonOpts := run.opts.JSON
	if jsonOpts.StoreModel == "" {
		jsonOpts.StoreModel = run.build.ModelLabel
	}
	a.executeJSONChat(w, r, chatExecutionRequest{
		RunContext:          run.runCtx,
		Engine:              run.build.Engine,
		RunRequest:          run.opts.chatRunRequest,
		History:             run.history,
		RunID:               prun.ID,
		UserID:              run.opts.UserID,
		CheckedOutWorkspace: run.opts.CheckedOutWorkspace,
	}, jsonOpts)
	return true
}

type chatTargetHandleRequest struct {
	chatRunRequest
	Target   chatDispatchTarget
	UserID   *int64
	Owner    int64
	Fallback chatTargetDescriptor
}

func (a *app) handleChatTarget(w http.ResponseWriter, r *http.Request, req chatTargetHandleRequest) bool {
	descriptor, ok := a.describeChatTarget(chatTargetDescribeRequest{
		Target:               req.Target,
		SessionID:            req.SessionID,
		ProjectID:            req.ProjectID,
		ObjectiveID:          req.ObjectiveID,
		SystemPromptOverride: req.SystemPrompt,
		Owner:                req.Owner,
		CheckedOutWorkspace:  req.Fallback.CheckedOutWorkspace,
		MemorySettings:       chatMemorySettingsFromRunRequest(req.chatRunRequest),
	})
	if !ok {
		if req.Fallback.Build == nil {
			return false
		}
		descriptor = req.Fallback
	}

	if descriptor.RunContext == nil {
		descriptor.RunContext = r.Context()
	}
	return a.dispatchBuiltChatTarget(w, r, descriptor.dispatch(req.chatRunRequest, req.UserID))
}
