package agentd

import (
	"context"
	"net/http"

	chatpkg "manifold/internal/agentd/chat"
	"manifold/internal/auth"
	persist "manifold/internal/persistence"
	"manifold/internal/pulse"
)

func (a *app) chatDeps() chatpkg.Deps {
	if a == nil {
		return chatpkg.Deps{}
	}
	return chatpkg.Deps{
		SummaryInstructions:                    a.currentSummaryInstructions,
		Cfg:                                    a.cfg,
		HTTPClient:                             a.httpClient,
		AuthResolver:                           a.providerAuth,
		BaseToolRegistry:                       a.baseToolRegistry,
		ToolIndex:                              a.toolIndex,
		SpecStore:                              a.specStore,
		TeamStore:                              a.teamStore,
		ResolveSpecialistAPIKey:                a.resolveSpecialistAPIKey,
		MCPPool:                                a.mcpPool,
		WorkspaceManager:                       a.workspaceManager,
		CloneEngineForUser:                     a.cloneEngineForUser,
		SpecialistsRegistryForUser:             a.specialistsRegistryForUser,
		ComposeSystemPromptForUserWithOverride: a.composeSystemPromptForUserWithOverride,
		ConfigureBeliefRunState:                a.configureBeliefRunState,
		AttachSessionEvolvingMemory:            a.attachSessionEvolvingMemory,
		ConfigureUnifiedMemoryRuntime:          a.configureUnifiedMemoryRuntime,
		ResolveTeamOrchestratorSpecialist:      a.resolveTeamOrchestratorSpecialist,
		TeamDelegator:                          a,
		EvolvingConfig:                         a.evolvingCfg,
		ReMemMaxInnerSteps:                     a.rememMaxInnerSteps,
		NewSkillReadTool:                       newSkillReadTool,
		NewSkillSearchTool:                     newSkillSearchTool,
		HarnessRunConfig:                       harnessRunConfig,
		HarnessOverrideConfig:                  harnessOverrideConfig,
		SkillStateRunConfig:                    skillStateRunConfig,
		SummaryCallTimeout:                     summaryCallTimeout,
	}
}

func (a *app) chatSessionHandlerDeps() chatpkg.SessionHandlerDeps {
	return chatpkg.SessionHandlerDeps{
		AuthEnabled: a.cfg != nil && a.cfg.Auth.Enabled,
		Store:       a.chatStore,
		ResolveAccess: func(ctx context.Context, r *http.Request) (chatpkg.SessionAccess, error) {
			u, ok := auth.CurrentUser(ctx)
			if !ok {
				return chatpkg.SessionAccess{}, chatpkg.ErrUnauthorized
			}
			userID, isAdmin, err := resolveChatAccess(ctx, a.authStore, u)
			if err != nil {
				return chatpkg.SessionAccess{}, err
			}
			return chatpkg.SessionAccess{UserID: userID, CurrentUser: u, IsAdmin: isAdmin}, nil
		},
		ReservedSessions: func(ctx context.Context, userID *int64) ([]persist.ChatSession, error) {
			sess, err := ensurePulseChatSession(ctx, a.chatStore, pulse.LocalRoomID, pulseAgentSessionID())
			if err != nil {
				return nil, err
			}
			return []persist.ChatSession{sess}, nil
		},
		OverlaySessions: func(ctx context.Context, userID *int64, sessions []persist.ChatSession) []persist.ChatSession {
			return a.overlayCommandPolicySessionStates(ctx, userID, sessions)
		},
		OverlaySession: func(ctx context.Context, userID *int64, session persist.ChatSession) persist.ChatSession {
			return a.overlayCommandPolicySessionState(ctx, userID, session)
		},
		EnsureTemporaryProject: a.ensureTemporaryChatProject,
		RequestOwner:           chatRequestOwner,
	}
}
