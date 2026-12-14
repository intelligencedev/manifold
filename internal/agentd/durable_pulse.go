package agentd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"manifold/internal/durable"
	"manifold/internal/persistence"
	"manifold/internal/pulse"
)

const (
	durablePulseQueue       = "pulse"
	durablePulseRunTaskName = "pulse.run"

	pulseRunReasonScheduled = "scheduled"
	pulseRunReasonManual    = "manual"
)

type pulseRunEnvelope struct {
	token       string
	roomID      string
	routeTarget string
	taskID      string
	reason      string
	now         time.Time
}

type durablePulseRunParams struct {
	roomID      string
	routeTarget string
	taskID      string
	projectID   string
	reason      string
}

func (a *app) durablePulseAvailable() bool {
	if a == nil || a.durableClient == nil || a.durableStore == nil || a.durableRegistry == nil {
		return false
	}
	_, ok := a.durableRegistry.Get(durablePulseQueue, durablePulseRunTaskName)
	return ok
}

func (a *app) enqueuePulseTaskRun(ctx context.Context, room persistence.PulseRoom, task persistence.PulseTask, reason, reviewedRun string, now time.Time) (persistence.PulseTask, error) {
	if a == nil || a.pulseRuntime == nil || a.pulseRuntime.store == nil {
		return persistence.PulseTask{}, errors.New("pulse runtime unavailable")
	}
	if !a.durablePulseAvailable() {
		return persistence.PulseTask{}, errors.New("durable pulse backend unavailable")
	}
	run, err := newPulseRunEnvelope(room, task, reason, now)
	if err != nil {
		return persistence.PulseTask{}, persistence.ErrNotFound
	}

	claimed, err := a.claimPulseRun(ctx, run)
	if err != nil {
		return persistence.PulseTask{}, err
	}
	if !claimed {
		latest, latestErr := a.pulseTaskInRoute(ctx, run.roomID, run.routeTarget, run.taskID)
		if latestErr != nil {
			return persistence.PulseTask{}, latestErr
		}
		return latest, nil
	}
	defer func() {
		_ = a.pulseRuntime.store.ClearRoomClaim(context.WithoutCancel(ctx), run.roomID, run.routeTarget, run.token)
	}()

	latestRoom, err := a.pulseRuntime.store.GetRoom(ctx, run.roomID, run.routeTarget)
	if err != nil {
		return persistence.PulseTask{}, err
	}
	latest, err := a.pulseTaskInRoute(ctx, run.roomID, run.routeTarget, run.taskID)
	if err != nil {
		return persistence.PulseTask{}, err
	}
	if !latestRoom.Enabled || !latest.Enabled {
		return latest, errors.New("pulse task is disabled")
	}
	// Re-read schedule and authority under the claim. A paused or edited
	// task and a stale result from an earlier poll must never start work.
	if run.reason == pulseRunReasonScheduled {
		plan := a.pulseRuntime.service.EvaluateRoom(run.now, latestRoom, []persistence.PulseTask{latest}, run.routeTarget)
		if len(plan.DueTasks) == 0 || latest.ActiveDurableTaskID != "" {
			return latest, nil
		}
	} else if id := latest.ActiveDurableTaskID; id != "" {
		prior, found, err := a.durableStore.GetTask(ctx, systemUserID, id)
		if err != nil {
			return latest, err
		}
		if found && durableRunActive(prior.Status) {
			return latest, nil
		}
		if reviewedRun != id {
			return latest, errors.New("review the interrupted Pulse run before starting again")
		}
	} else if reviewedRun != "" {
		return latest, errors.New("Pulse run changed since review")
	}

	spawn, err := a.spawnPulseRunTask(ctx, run, latestRoom, latest)
	if err != nil {
		return latest, err
	}
	updated, err := a.pulseRuntime.store.MarkTaskRunQueued(ctx, run.roomID, run.routeTarget, run.taskID, spawn.TaskID)
	if err != nil {
		_ = a.durableClient.Cancel(context.WithoutCancel(ctx), systemUserID, spawn.TaskID)
		return latest, err
	}
	return updated, nil
}

func newPulseRunEnvelope(room persistence.PulseRoom, task persistence.PulseTask, reason string, now time.Time) (pulseRunEnvelope, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = pulseRunReasonScheduled
	}
	run := pulseRunEnvelope{
		token:       uuid.NewString(),
		roomID:      strings.TrimSpace(room.RoomID),
		routeTarget: strings.TrimSpace(task.RouteTarget),
		taskID:      strings.TrimSpace(task.ID),
		reason:      reason,
		now:         now,
	}
	if run.routeTarget == "" {
		run.routeTarget = strings.TrimSpace(room.RouteTarget)
	}
	if run.roomID == "" || run.taskID == "" {
		return pulseRunEnvelope{}, persistence.ErrNotFound
	}
	return run, nil
}

func (a *app) claimPulseRun(ctx context.Context, run pulseRunEnvelope) (bool, error) {
	lease := defaultPulseLease
	if a.pulseRuntime.lease > 0 {
		lease = a.pulseRuntime.lease
	}
	return a.pulseRuntime.store.ClaimRoom(ctx, run.roomID, run.routeTarget, run.token, time.Now().UTC().Add(lease))
}

func (a *app) spawnPulseRunTask(ctx context.Context, run pulseRunEnvelope, room persistence.PulseRoom, task persistence.PulseTask) (durable.SpawnResult, error) {
	return a.durableClient.Spawn(ctx, durable.SpawnRequest{
		Queue:  durablePulseQueue,
		Name:   durablePulseRunTaskName,
		UserID: systemUserID,
		Params: map[string]any{
			"room_id":      run.roomID,
			"route_target": run.routeTarget,
			"task_id":      run.taskID,
			"project_id":   strings.TrimSpace(room.ProjectID),
			"reason":       run.reason,
			"requested_at": run.now.Format(time.RFC3339Nano),
		},
		IdempotencyKey: pulseRunIdempotencyKey(run.reason, run.roomID, run.routeTarget, task, run.now),
		RetryPolicy:    durable.RetryPolicy{MaxAttempts: 1},
	})
}

// durableRunActive reports whether a durable task is still in flight.
func durableRunActive(status durable.TaskStatus) bool {
	return status == durable.TaskStatusQueued || status == durable.TaskStatusRunning || status == durable.TaskStatusWaiting
}

// applyPulseTaskRunState reports the durable run backing a pulse task, for
// both manual and scheduled executions. An active run is only reported while
// its durable record exists and has not reached a terminal state: a run that
// finished, crashed, or was pruned is reported as the last run instead, so a
// lost record cannot pin a task to "queued" forever.
func (a *app) applyPulseTaskRunState(ctx context.Context, response *pulseTaskResponse, task persistence.PulseTask) {
	if a == nil || a.durableStore == nil || response == nil {
		return
	}
	if activeRunID := strings.TrimSpace(task.ActiveDurableTaskID); activeRunID != "" {
		durableTask, found, err := a.durableStore.GetTask(ctx, systemUserID, activeRunID)
		switch {
		case err != nil || !found:
			response.ReviewRunID = activeRunID
		case durableRunActive(durableTask.Status):
			response.ActiveRunID = activeRunID
			response.ActiveRunStatus = string(durableTask.Status)
			queuedAt := durableTask.CreatedAt
			response.ActiveRunQueuedAt = &queuedAt
		default:
			response.ReviewRunID = activeRunID
			response.LastRunID = activeRunID
			response.LastRunStatus = string(durableTask.Status)
		}
	}
	if response.LastRunID != "" {
		return
	}
	if lastRunID := strings.TrimSpace(task.LastDurableTaskID); lastRunID != "" {
		response.LastRunID = lastRunID
		if durableTask, found, err := a.durableStore.GetTask(ctx, systemUserID, lastRunID); err == nil && found {
			response.LastRunStatus = string(durableTask.Status)
		}
	}
}

func pulseRunIdempotencyKey(reason, roomID, routeTarget string, task persistence.PulseTask, now time.Time) string {
	reason = strings.TrimSpace(reason)
	if reason == pulseRunReasonManual {
		return "pulse:manual:" + uuid.NewString()
	}
	// Identify the logical occurrence, independent of the poll or wake
	// time. An interval advances only when its preceding run completes.
	task, _ = pulse.NormalizeTaskSchedule(task)
	var slot string
	switch task.ScheduleType {
	case pulse.ScheduleOnceAt:
		slot = task.SpecificAt.UTC().Format(time.RFC3339Nano)
	case pulse.ScheduleDailyTime:
		slot = now.Local().Format(time.DateOnly)
	default:
		slot = task.LastRunAt.UTC().Format(time.RFC3339Nano)
	}
	return fmt.Sprintf("pulse:%q:%q:%q:%s:%s", roomID, routeTarget, task.ID, task.ScheduleType, slot)
}

func (a *app) pulseTaskInRoute(ctx context.Context, roomID, routeTarget, taskID string) (persistence.PulseTask, error) {
	if a == nil || a.pulseRuntime == nil || a.pulseRuntime.store == nil {
		return persistence.PulseTask{}, errors.New("pulse runtime unavailable")
	}
	tasks, err := a.pulseRuntime.store.ListTasks(ctx, roomID, routeTarget)
	if err != nil {
		return persistence.PulseTask{}, err
	}
	taskID = strings.TrimSpace(taskID)
	for _, task := range tasks {
		if task.ID == taskID {
			return task, nil
		}
	}
	return persistence.PulseTask{}, persistence.ErrNotFound
}

func (a *app) runDurablePulseTask(ctx context.Context, params map[string]any) (map[string]any, error) {
	tc, ok := durable.FromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("durable task context unavailable")
	}
	if err := durable.CheckAttempt(ctx); err != nil {
		return nil, err
	}
	run, err := parseDurablePulseRunParams(params)
	if err != nil {
		return nil, err
	}
	room, err := a.pulseRuntime.store.GetRoom(ctx, run.roomID, run.routeTarget)
	if err != nil {
		return nil, err
	}
	task, err := a.pulseTaskInRoute(ctx, run.roomID, run.routeTarget, run.taskID)
	if err != nil {
		return nil, err
	}
	if task.LastDurableTaskID == tc.Task.ID {
		if _, success, err := tc.Store.GetCheckpoint(ctx, tc.Task.ID, "pulse.success"); err != nil {
			return nil, err
		} else if !success {
			return nil, errors.New("Pulse finished without a confirmed success. Check the previous result")
		}
		return map[string]any{"ok": true, "room_id": run.roomID, "route_target": run.routeTarget, "task_id": run.taskID, "summary": task.LastResultSummary}, nil
	}
	// Spawning and linking are separate store calls. Never issue an effect
	// before publication or after another task took its place.
	if task.ActiveDurableTaskID != tc.Task.ID {
		if err := durable.SleepFor(ctx, "pulse.link", time.Second); err != nil {
			return nil, err
		}
		return nil, errors.New("Pulse run no longer owns this task")
	}
	if !room.Enabled || !task.Enabled || strings.TrimSpace(room.ProjectID) != run.projectID {
		return nil, errors.New("Pulse schedule paused or project changed before execution")
	}
	now := time.Now().UTC()
	prompt := buildSingleTaskPulsePrompt(now, room, task, run.routeTarget)

	if err := durable.CheckAttempt(ctx); err != nil {
		return nil, err
	}
	// A specialist may already have changed external state when its lease
	// is lost. Never replay that uncertain action during reclamation.
	if err := beginPulseEffect(ctx, tc); err != nil {
		return nil, err
	}
	recordDurablePulseStarted(ctx, run, task)
	result, runErr := a.runPulseScope(ctx, run.roomID, run.routeTarget, run.projectID, prompt, task.Title)
	if err := durable.CheckAttempt(ctx); err != nil {
		return nil, err
	}
	if runErr == nil {
		if _, err := tc.Store.SaveCheckpoint(ctx, tc.Task.ID, "pulse.success", []byte("true")); err != nil {
			return nil, err
		}
	}
	recordDurablePulseFinished(ctx, run, result, runErr)
	if err := a.completeDurablePulseRun(ctx, tc.Task.ID, run, result, runErr); err != nil {
		if runErr != nil {
			return nil, fmt.Errorf("%w; complete pulse: %v", runErr, err)
		}
		return nil, err
	}
	if runErr != nil {
		return nil, runErr
	}
	return map[string]any{
		"ok":           true,
		"room_id":      run.roomID,
		"route_target": run.routeTarget,
		"task_id":      run.taskID,
		"summary":      result,
	}, nil
}

func parseDurablePulseRunParams(params map[string]any) (durablePulseRunParams, error) {
	run := durablePulseRunParams{}
	run.roomID, _ = params["room_id"].(string)
	run.routeTarget, _ = params["route_target"].(string)
	run.taskID, _ = params["task_id"].(string)
	run.projectID, _ = params["project_id"].(string)
	run.reason, _ = params["reason"].(string)
	run.roomID = strings.TrimSpace(run.roomID)
	run.routeTarget = strings.TrimSpace(run.routeTarget)
	run.taskID = strings.TrimSpace(run.taskID)
	run.projectID = strings.TrimSpace(run.projectID)
	run.reason = strings.TrimSpace(run.reason)
	if run.roomID == "" || run.taskID == "" {
		return durablePulseRunParams{}, fmt.Errorf("room_id and task_id are required")
	}
	return run, nil
}

func buildSingleTaskPulsePrompt(now time.Time, room persistence.PulseRoom, task persistence.PulseTask, routeTarget string) string {
	service := pulse.NewService()
	plan := service.EvaluateRoom(now, room, []persistence.PulseTask{task}, routeTarget)
	for i := range plan.Tasks {
		if plan.Tasks[i].Task.ID != task.ID {
			continue
		}
		plan.Tasks[i].Due = true
		plan.Tasks[i].RemainingHuman = "now"
		plan.Tasks[i].NextRunAt = now
	}
	plan.DueTasks = []persistence.PulseTask{task}
	return service.BuildPrompt(now, plan, defaultPulsePollInterval)
}

func recordDurablePulseStarted(ctx context.Context, run durablePulseRunParams, task persistence.PulseTask) {
	_, _ = durable.RecordEvent(ctx, "pulse.started", map[string]any{
		"room_id":      run.roomID,
		"route_target": run.routeTarget,
		"task_id":      run.taskID,
		"title":        task.Title,
		"reason":       run.reason,
	})
}

func recordDurablePulseFinished(ctx context.Context, run durablePulseRunParams, result string, runErr error) {
	if runErr != nil {
		_, _ = durable.RecordEvent(ctx, "pulse.failed", map[string]any{
			"room_id":      run.roomID,
			"route_target": run.routeTarget,
			"task_id":      run.taskID,
			"error":        runErr.Error(),
		})
		return
	}
	_, _ = durable.RecordEvent(ctx, "pulse.completed", map[string]any{
		"room_id":      run.roomID,
		"route_target": run.routeTarget,
		"task_id":      run.taskID,
		"summary":      result,
	})
}

func (a *app) completeDurablePulseRun(ctx context.Context, durableTaskID string, run durablePulseRunParams, result string, runErr error) error {
	if runErr != nil {
		if err := a.recordPulseRunFailure(ctx, durableTaskID, run, runErr); err != nil {
			return fmt.Errorf("record pulse failure in chat: %w", err)
		}
	}
	completion := persistence.RoomPulseCompletion{
		RoomID:        run.roomID,
		RouteTarget:   run.routeTarget,
		DurableTaskID: durableTaskID,
		CompletedAt:   time.Now().UTC(),
		Summary:       result,
		DueTaskIDs:    []string{run.taskID},
	}
	if runErr != nil {
		completion.Error = runErr.Error()
	}
	return a.pulseRuntime.store.CompleteRoomPulse(ctx, completion)
}

func (a *app) recordPulseRunFailure(ctx context.Context, durableTaskID string, run durablePulseRunParams, runErr error) error {
	if _, err := ensurePulseChatSession(ctx, a.chatStore, run.roomID, pulseAgentSessionID()); err != nil {
		return err
	}
	title := run.taskID
	if task, err := a.pulseTaskInRoute(ctx, run.roomID, run.routeTarget, run.taskID); err == nil {
		title = task.Title
	}
	content := fmt.Sprintf("**Pulse run failed: %s**\n\n%s", title, runErr.Error())
	return a.chatStore.AppendMessagesOnce(ctx, nil, pulseAgentSessionID(), []persistence.ChatMessage{{
		ID:        "pulse-failure-" + durableTaskID,
		Role:      "assistant",
		Content:   content,
		CreatedAt: time.Now().UTC(),
	}}, previewSnippet(content), "")
}

// beginPulseEffect records intent before leaving the local store. A reclaimed
// attempt can proceed only when its predecessor never reached this boundary.
func beginPulseEffect(ctx context.Context, tc durable.TaskContext) error {
	owner, err := durable.Step(ctx, "pulse.effect", func(context.Context) (string, error) { return tc.Run.ID, nil })
	if err != nil {
		return err
	}
	if owner == "" || owner != tc.Run.ID {
		return errors.New("Pulse was interrupted during execution. Check for external changes before running again")
	}
	return durable.CheckAttempt(ctx)
}
