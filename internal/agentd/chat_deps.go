package agentd

import (
	"context"

	chatpkg "manifold/internal/agentd/chat"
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
		ToolIndex:                              a.currentTools().index,
		SpecStore:                              a.specStore,
		TeamStore:                              a.teamStore,
		ResolveSpecialistAPIKey:                a.resolveSpecialistAPIKey,
		WorkspaceManager:                       a.workspaceManager,
		CloneEngineForUser:                     a.cloneEngineForUser,
		SpecialistsRegistryForUser:             a.specialistsRegistry,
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
	}
}

func (a *app) chatSessionHandlerDeps() chatpkg.SessionHandlerDeps {
	return chatpkg.SessionHandlerDeps{
		Store: a.chatStore,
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
	}
}
