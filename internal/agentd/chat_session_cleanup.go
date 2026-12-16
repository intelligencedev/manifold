package agentd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/auth"
	persist "manifold/internal/persistence"
)

// Call with chatProjectMu held so that an old project cannot be rearmed
// while its session is being moved or deleted.
func (a *app) stopChatBrowsers(owner int64, sessionID string) {
	a.chromeBrowser.Chat().Stop(owner, sessionID)
	a.browserChat.Stop(owner, sessionID)
	a.safariSessions.Stop(owner, sessionID)
}

// deleteChatSession removes session-owned resources before dropping the session
// record. If cleanup fails, the project association remains available to retry.
func (a *app) deleteChatSession(ctx context.Context, userID *int64, owner int64, sessionID string) error {
	if sessionID == pulseAgentSessionID() {
		return persist.ErrForbidden
	}
	a.chatProjectMu.Lock()
	defer a.chatProjectMu.Unlock()
	sess, err := a.chatStore.GetSession(ctx, userID, sessionID)
	if err != nil {
		return err
	}
	deleteProject, err := a.shouldDeleteTemporaryChatProject(ctx, owner, sess)
	if err != nil {
		return fmt.Errorf("check temporary chat project: %w", err)
	}
	if err := a.deleteCommandPolicySessionOverride(ctx, userID, sessionID); err != nil {
		return fmt.Errorf("delete command policy session override: %w", err)
	}
	a.stopChatBrowsers(owner, sessionID)
	a.chatTerminals.closeProject(sessionID, "")
	if deleteProject {
		if err := a.projectsService.DeleteTemporaryProject(ctx, owner, strings.TrimSpace(sess.ProjectID)); err != nil {
			return fmt.Errorf("delete temporary chat project: %w", err)
		}
	}
	return a.chatStore.DeleteSession(ctx, userID, sessionID)
}

// deleteChatSessionAndRuns is the user's delete: it first cancels the
// session's unfinished runs. Runs clean up their own ephemeral session through
// deleteChatSession and must not cancel themselves.
func (a *app) deleteChatSessionAndRuns(ctx context.Context, userID *int64, owner int64, sessionID string) error {
	if sessionID == pulseAgentSessionID() {
		return persist.ErrForbidden
	}
	if _, err := a.chatStore.GetSession(ctx, userID, sessionID); err != nil {
		return err
	}
	if err := a.cancelSessionChatRuns(ctx, userID, sessionID); err != nil {
		return fmt.Errorf("cancel session runs: %w", err)
	}
	return a.deleteChatSession(ctx, userID, owner, sessionID)
}

func (a *app) cleanupEphemeralChatSession(ctx context.Context, userID *int64, sessionID string) {
	if a.chatStore == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	// A cancelled run still owns its temporary files and must clean them up.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	currentUser, _ := auth.CurrentUser(ctx)
	if err := a.deleteChatSession(ctx, userID, chatRequestOwner(currentUser, userID), sessionID); err != nil && !errors.Is(err, persist.ErrNotFound) {
		log.Warn().Err(err).Str("session", sessionID).Msg("cleanup_ephemeral_chat_session_failed")
	}
}
