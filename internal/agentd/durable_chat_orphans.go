package agentd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rs/zerolog/log"

	"manifold/internal/durable"
	persist "manifold/internal/persistence"
)

// unfinishedChatRunStatuses are the states in which a chat run still holds
// work or an approval prompt.
var unfinishedChatRunStatuses = []durable.TaskStatus{durable.TaskStatusQueued, durable.TaskStatusRunning, durable.TaskStatusWaiting}

// listChatRuns returns every chat run of a user in the given state.
func (a *app) listChatRuns(ctx context.Context, userID int64, status durable.TaskStatus) ([]durable.Task, error) {
	var out []durable.Task
	for offset := 0; ; {
		page, err := a.durableClient.ListTasksPage(ctx, userID, durable.TaskListFilter{Queue: durableChatQueue, Name: durableChatRunTaskName, Status: status, Limit: durable.MaxTaskListLimit, Offset: offset})
		if err != nil {
			return nil, err
		}
		out = append(out, page.Tasks...)
		if !page.HasMore || len(page.Tasks) == 0 {
			return out, nil
		}
		offset += len(page.Tasks)
	}
}

// cancelSessionChatRuns cancels every unfinished run of a session. Deleting a
// session must not leave a run behind: a running one would keep spending, and
// one waiting on an approval would wait forever because nothing can show its
// prompt again.
func (a *app) cancelSessionChatRuns(ctx context.Context, userID *int64, sessionID string) error {
	if a == nil || a.durableClient == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	durableUserID := systemUserID
	if userID != nil {
		durableUserID = *userID
	}
	// Run parameters hold the normalized form of the session ID.
	sessionID = normalizeClientChatSessionID(sessionID)
	for _, status := range unfinishedChatRunStatuses {
		tasks, err := a.listChatRuns(ctx, durableUserID, status)
		if err != nil {
			return err
		}
		for _, task := range tasks {
			if durableChatTaskMetadataFromTask(task).sessionID != sessionID {
				continue
			}
			if err := a.cancelDurableTask(ctx, durableUserID, task.ID); err != nil && !errors.Is(err, durable.ErrNotFound) && !errors.Is(err, durable.ErrTaskNotFound) {
				return fmt.Errorf("cancel chat run %s: %w", task.ID, err)
			}
		}
	}
	return nil
}

// cancelOrphanedChatRuns cancels runs parked on an approval that nobody can
// answer any more: the session is gone, or a later run in the same session
// shows the user moved on. Such a run has no timeout, so without this it stays
// waiting for good and keeps being offered for recovery.
func (a *app) cancelOrphanedChatRuns(ctx context.Context) {
	if a == nil || a.durableClient == nil || a.durableStore == nil || a.chatStore == nil {
		return
	}
	waiting, err := a.listChatRuns(ctx, systemUserID, durable.TaskStatusWaiting)
	if err != nil || len(waiting) == 0 {
		if err != nil && ctx.Err() == nil {
			log.Warn().Err(err).Msg("durable_chat_orphan_scan_failed")
		}
		return
	}
	latest, err := a.latestChatRunBySession(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Warn().Err(err).Msg("durable_chat_orphan_scan_failed")
		}
		return
	}
	for _, task := range waiting {
		sessionID := durableChatTaskMetadataFromTask(task).sessionID
		reason, orphaned := a.chatRunOrphanReason(ctx, task, sessionID, latest[sessionID])
		if !orphaned {
			continue
		}
		if err := a.cancelDurableTask(ctx, systemUserID, task.ID); err != nil {
			log.Warn().Err(err).Str("run_id", task.ID).Msg("durable_chat_orphan_cancel_failed")
			continue
		}
		log.Info().Str("run_id", task.ID).Str("reason", reason).Msg("durable_chat_orphan_cancelled")
	}
}

func (a *app) chatRunOrphanReason(ctx context.Context, task durable.Task, sessionID string, latest durable.Task) (string, bool) {
	if sessionID == "" {
		// Unreadable parameters say nothing about the session; leave the run.
		return "", false
	}
	if _, err := a.chatStore.GetSession(ctx, nil, sessionID); errors.Is(err, persist.ErrNotFound) {
		return "session_deleted", true
	}
	if latest.ID != "" && latest.ID != task.ID && latest.CreatedAt.After(task.CreatedAt) {
		return "superseded", true
	}
	return "", false
}

// latestChatRunBySession returns the newest chat run of each session, in any
// state.
func (a *app) latestChatRunBySession(ctx context.Context) (map[string]durable.Task, error) {
	latest := map[string]durable.Task{}
	for offset := 0; ; {
		page, err := a.durableClient.ListTasksPage(ctx, systemUserID, durable.TaskListFilter{Queue: durableChatQueue, Name: durableChatRunTaskName, Limit: durable.MaxTaskListLimit, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, task := range page.Tasks {
			sessionID := durableChatTaskMetadataFromTask(task).sessionID
			if current, ok := latest[sessionID]; !ok || task.CreatedAt.After(current.CreatedAt) {
				latest[sessionID] = task
			}
		}
		if !page.HasMore || len(page.Tasks) == 0 {
			return latest, nil
		}
		offset += len(page.Tasks)
	}
}
