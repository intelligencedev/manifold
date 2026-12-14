package agentd

import (
	"context"
	"errors"
	"strings"
	"time"

	"manifold/internal/persistence"
	"manifold/internal/pulse"
)

// upsertPulseTask persists a scheduled task. An empty route target routes the
// run to the default orchestrator.
func (a *app) upsertPulseTask(ctx context.Context, taskID string, req pulseTaskUpsertRequest) (pulseTaskResponse, error) {
	resolvedTarget := strings.TrimSpace(req.RouteTarget)
	if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Prompt) == "" {
		return pulseTaskResponse{}, errors.New("title and prompt are required")
	}
	schedule, err := pulseScheduleFromRequest(req.ScheduleType, req.IntervalSeconds, req.SpecificTime, req.SpecificAt)
	if err != nil {
		return pulseTaskResponse{}, err
	}
	scope, err := a.pulseRuntime.store.EnsureRoom(ctx, pulse.LocalRoomID, resolvedTarget)
	if err != nil {
		return pulseTaskResponse{}, err
	}
	task := persistence.PulseTask{
		ID:              strings.TrimSpace(taskID),
		RoomID:          pulse.LocalRoomID,
		RouteTarget:     resolvedTarget,
		Title:           strings.TrimSpace(req.Title),
		Prompt:          strings.TrimSpace(req.Prompt),
		ScheduleType:    schedule.ScheduleType,
		IntervalSeconds: schedule.IntervalSeconds,
		SpecificTime:    schedule.SpecificTime,
		SpecificAt:      schedule.SpecificAt,
		Enabled:         scope.Enabled,
	}
	if req.Enabled != nil {
		task.Enabled = *req.Enabled
	}
	stored, err := a.pulseRuntime.store.UpsertTask(ctx, task)
	if err != nil {
		return pulseTaskResponse{}, err
	}
	return a.pulseTaskResponseFor(ctx, scope, stored)
}

func (a *app) patchPulseTask(ctx context.Context, taskID string, req pulseTaskPatchRequest) (pulseTaskResponse, error) {
	scope, task, err := a.pulseTaskByID(ctx, taskID)
	if err != nil {
		return pulseTaskResponse{}, err
	}
	applyPulseTaskPatchFields(&task, req)
	if err := applyPulseTaskSchedulePatch(&task, req); err != nil {
		return pulseTaskResponse{}, err
	}
	if req.Enabled != nil {
		task.Enabled = *req.Enabled
	}
	previousRouteTarget := scope.RouteTarget
	if _, err := a.pulseRuntime.store.EnsureRoom(ctx, pulse.LocalRoomID, task.RouteTarget); err != nil {
		return pulseTaskResponse{}, err
	}
	stored, err := a.pulseRuntime.store.UpsertTask(ctx, task)
	if err != nil {
		return pulseTaskResponse{}, err
	}
	if previousRouteTarget != stored.RouteTarget {
		if err := a.pulseRuntime.store.DeleteTask(ctx, pulse.LocalRoomID, previousRouteTarget, stored.ID); err != nil && !errors.Is(err, persistence.ErrNotFound) {
			return pulseTaskResponse{}, err
		}
	}
	updatedScope, err := a.pulseRuntime.store.GetRoom(ctx, pulse.LocalRoomID, stored.RouteTarget)
	if err != nil {
		updatedScope = scope
	}
	return a.pulseTaskResponseFor(ctx, updatedScope, stored)
}

func applyPulseTaskPatchFields(task *persistence.PulseTask, req pulseTaskPatchRequest) {
	if req.RouteTarget != nil {
		task.RouteTarget = strings.TrimSpace(*req.RouteTarget)
	}
	if req.Title != nil {
		task.Title = strings.TrimSpace(*req.Title)
	}
	if req.Prompt != nil {
		task.Prompt = strings.TrimSpace(*req.Prompt)
	}
	if req.IntervalSeconds != nil {
		task.ScheduleType = pulse.ScheduleInterval
		task.IntervalSeconds = *req.IntervalSeconds
		task.SpecificTime = ""
		task.SpecificAt = time.Time{}
	}
}

func applyPulseTaskSchedulePatch(task *persistence.PulseTask, req pulseTaskPatchRequest) error {
	if req.ScheduleType == nil && req.SpecificTime == nil && req.SpecificAt == nil {
		return nil
	}
	scheduleType, intervalSeconds, specificTime, specificAt := pulseTaskSchedulePatchValues(*task, req)
	schedule, err := pulseScheduleFromRequest(scheduleType, intervalSeconds, specificTime, specificAt)
	if err != nil {
		return err
	}
	task.ScheduleType = schedule.ScheduleType
	task.IntervalSeconds = schedule.IntervalSeconds
	task.SpecificTime = schedule.SpecificTime
	task.SpecificAt = schedule.SpecificAt
	return nil
}

func pulseTaskSchedulePatchValues(task persistence.PulseTask, req pulseTaskPatchRequest) (string, int, string, string) {
	scheduleType := task.ScheduleType
	if req.ScheduleType != nil {
		scheduleType = *req.ScheduleType
	}
	intervalSeconds := task.IntervalSeconds
	if req.IntervalSeconds != nil {
		intervalSeconds = *req.IntervalSeconds
	}
	specificTime := task.SpecificTime
	if req.SpecificTime != nil {
		specificTime = *req.SpecificTime
	}
	specificAt := ""
	if !task.SpecificAt.IsZero() {
		specificAt = task.SpecificAt.Format(time.RFC3339)
	}
	if req.SpecificAt != nil {
		specificAt = *req.SpecificAt
	}
	scheduleType, specificTime, specificAt = normalizePulseTaskSchedulePatch(scheduleType, specificTime, specificAt, req)
	return scheduleType, intervalSeconds, specificTime, specificAt
}

func normalizePulseTaskSchedulePatch(scheduleType, specificTime, specificAt string, req pulseTaskPatchRequest) (string, string, string) {
	if req.ScheduleType == nil {
		return scheduleType, specificTime, specificAt
	}
	switch strings.TrimSpace(*req.ScheduleType) {
	case pulse.ScheduleDailyTime:
		if req.SpecificAt == nil {
			specificAt = ""
		}
	case pulse.ScheduleOnceAt:
		if req.SpecificTime == nil {
			specificTime = ""
		}
	case pulse.ScheduleInterval:
		if req.SpecificTime == nil {
			specificTime = ""
		}
		if req.SpecificAt == nil {
			specificAt = ""
		}
	}
	return scheduleType, specificTime, specificAt
}

func (a *app) patchPulseTaskEnabled(ctx context.Context, taskID string, enabled *bool) (pulseTaskResponse, error) {
	return a.patchPulseTask(ctx, taskID, pulseTaskPatchRequest{Enabled: enabled})
}

func (a *app) forcePulseTaskRunNow(ctx context.Context, taskID, reviewedRun string) (pulseTaskResponse, error) {
	scope, task, err := a.pulseTaskByID(ctx, taskID)
	if err != nil {
		return pulseTaskResponse{}, err
	}
	stored, err := a.enqueuePulseTaskRun(ctx, scope, task, pulseRunReasonManual, reviewedRun, time.Now().UTC())
	if err != nil {
		return pulseTaskResponse{}, err
	}
	return a.pulseTaskResponseFor(ctx, scope, stored)
}

func (a *app) deletePulseTask(ctx context.Context, taskID string) error {
	scope, task, err := a.pulseTaskByID(ctx, taskID)
	if err != nil {
		return err
	}
	return a.pulseRuntime.store.DeleteTask(ctx, scope.RoomID, scope.RouteTarget, task.ID)
}

func (a *app) pulseTaskByID(ctx context.Context, taskID string) (persistence.PulseRoom, persistence.PulseTask, error) {
	scopes, err := a.pulseRuntime.store.ListRooms(ctx, "")
	if err != nil {
		return persistence.PulseRoom{}, persistence.PulseTask{}, err
	}
	for _, scope := range scopes {
		if scope.RoomID != pulse.LocalRoomID {
			continue
		}
		tasks, err := a.pulseRuntime.store.ListTasks(ctx, scope.RoomID, scope.RouteTarget)
		if err != nil {
			return persistence.PulseRoom{}, persistence.PulseTask{}, err
		}
		for _, task := range tasks {
			if task.ID == taskID {
				return scope, task, nil
			}
		}
	}
	return persistence.PulseRoom{}, persistence.PulseTask{}, persistence.ErrNotFound
}

func (a *app) pulseTaskResponseFor(ctx context.Context, scope persistence.PulseRoom, task persistence.PulseTask) (pulseTaskResponse, error) {
	planner := pulse.NewService()
	plan := planner.EvaluateRoom(time.Now().UTC(), scope, []persistence.PulseTask{task}, scope.RouteTarget)
	if len(plan.Tasks) == 0 {
		return pulseTaskResponse{}, persistence.ErrNotFound
	}
	return a.pulseTaskResponseFromStatus(ctx, plan.Tasks[0]), nil
}

func pulseScheduleFromRequest(scheduleType string, intervalSeconds int, specificTime, specificAt string) (persistence.PulseTask, error) {
	task := persistence.PulseTask{
		ScheduleType:    strings.TrimSpace(scheduleType),
		IntervalSeconds: intervalSeconds,
		SpecificTime:    strings.TrimSpace(specificTime),
	}
	if strings.TrimSpace(specificAt) != "" {
		parsed, err := parsePulseSpecificAt(strings.TrimSpace(specificAt))
		if err != nil {
			return task, errors.New("specificAt must be RFC3339 or YYYY-MM-DDTHH:MM")
		}
		task.SpecificAt = parsed
	}
	return pulse.NormalizeTaskSchedule(task)
}

func parsePulseSpecificAt(value string) (time.Time, error) {
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed, nil
	}
	if parsed, err := time.ParseInLocation("2006-01-02T15:04", value, time.Local); err == nil {
		return parsed, nil
	}
	return time.Time{}, errors.New("invalid specificAt")
}
