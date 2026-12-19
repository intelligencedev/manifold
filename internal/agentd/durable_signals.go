package agentd

import (
	"context"
	"time"

	"manifold/internal/durable"
	"manifold/internal/observability"
	"manifold/internal/signals"
)

func isDesktopChatRoot(task durable.Task) bool {
	return task.UserID == systemUserID && task.ParentTaskID == "" && task.Name == durableChatRunTaskName && task.Queue == durableChatQueue
}

func (a *app) priorChatTiming(ctx context.Context, tc durable.TaskContext) *durable.PriorTiming {
	if a.recorder == nil || !isDesktopChatRoot(tc.Task) {
		return nil
	}
	reader, ok := tc.Store.(interface {
		PriorInputTiming(context.Context, durable.Task, durable.Run, string) (durable.PriorTiming, bool)
	})
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	prior, ok := reader.PriorInputTiming(ctx, tc.Task, tc.Run, durableChatInputAnswerEvent(""))
	if !ok {
		return nil
	}
	return &prior
}

func addClaimTiming(ctx context.Context, task durable.Task, event *signals.RunEnded) {
	tc, ok := durable.FromContext(ctx)
	if !ok || tc.Run.TaskID != task.ID || tc.Run.Attempt != task.Attempt || task.CreatedAt.IsZero() {
		return
	}
	delay := tc.Run.StartedAt.Sub(task.CreatedAt)
	if delay < 0 || delay > event.Wall {
		return
	}
	if task.Attempt == 1 {
		event.QueueWait = delay
		event.Active = event.Wall - delay
		return
	}
	// Retry backoff or lost leases are not known input waits. Omit the
	// breakdown unless every prior interval was accounted for.
	if p := tc.Prior; p != nil && p.Active+p.Queued+p.Input == delay {
		event.QueueWait = p.Queued
		event.Active = p.Active + (event.Wall - delay)
		event.HumanWait = p.Input
	}
}

// The durable store owns terminality. The handler's return alone cannot
// distinguish a successful commit from suspension, retry or a lost lease.
func (a *app) observeDurableChat(ctx context.Context, task durable.Task, status durable.TaskStatus) {
	if !isDesktopChatRoot(task) {
		return
	}
	a.awake.track(task.ID, status == durable.TaskStatusRunning)
	if a.recorder == nil {
		return
	}
	c := signals.CorrelationFrom(ctx)
	c.RunID, c.TaskID, c.Operation = task.ID, task.ID, signals.OperationChat
	if c.SpanID == "" {
		c = c.ChildSpan()
	}
	ctx = signals.WithCorrelation(ctx, c)
	switch status {
	case durable.TaskStatusQueued:
		a.recorder.Record(ctx, signals.RunStateChanged{State: signals.RunQueued})
	case durable.TaskStatusRunning:
		a.recorder.Record(ctx, signals.RunStateChanged{State: signals.RunExecuting})
	case durable.TaskStatusWaiting:
		a.recorder.Record(ctx, signals.RunStateChanged{State: signals.RunWaitingHuman})
	default:
		if event, ok := durableChatEnd(status, time.Since(task.CreatedAt)); ok {
			// An input reply or retry advances the attempt number in the same
			// process. Only a task accepted before this runtime crossed a restart.
			if status == durable.TaskStatusFailed && a.durableStore != nil {
				if latest, found, err := a.durableStore.GetTask(context.WithoutCancel(ctx), task.UserID, task.ID); err == nil && found && isOutputLimitFailure(latest.Error) {
					event.Error = signals.ErrOutputLimit
				}
			}
			event.Resumed = !task.CreatedAt.IsZero() && task.CreatedAt.Before(a.runtimeStarted)
			a.power.annotate(task.CreatedAt, &event)
			if !event.Resumed {
				addClaimTiming(ctx, task, &event)
			}
			a.recorder.Record(ctx, event)
		}
	}
}

func (a *app) acceptedChat(ctx context.Context, id string) {
	if a.recorder == nil {
		return
	}
	c := signals.Correlation{RunID: id, TaskID: id, Operation: signals.OperationChat}.ChildSpan()
	ctx = signals.WithCorrelation(ctx, c)
	a.recorder.Record(ctx, signals.RunStarted{})
	a.recorder.Record(ctx, signals.RunStateChanged{State: signals.RunQueued})
}

func durableChatEnd(status durable.TaskStatus, wall time.Duration) (signals.RunEnded, bool) {
	event := signals.RunEnded{Wall: max(0, wall)}
	switch status {
	case durable.TaskStatusCompleted:
		event.Outcome = signals.OutcomeSuccess
		event.Mode = signals.ModeStreamed
	case durable.TaskStatusFailed:
		event.Outcome = signals.OutcomeFailed
		event.Error = signals.ErrUnknown
	case durable.TaskStatusCancelled:
		event.Outcome = signals.OutcomeCancelled
	default:
		return signals.RunEnded{}, false
	}
	return event, true
}

// Recovery is optional for non-desktop stores and in-memory recorders.
// Close the application database cursor before touching diagnostics.
func (a *app) reconcileDurableChat(ctx context.Context) error {
	reader, ok := a.durableStore.(interface {
		RecentCompletions(context.Context, int64, string, string, time.Time) ([]durable.Completion, error)
	})
	if !ok {
		return nil
	}
	writer, ok := a.recorder.(interface {
		ReconcileRuns(context.Context, []observability.RunCompletion) error
	})
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	tasks, err := reader.RecentCompletions(ctx, systemUserID, durableChatQueue, durableChatRunTaskName, time.Now().Add(-defaultDurableTaskRetention))
	if err != nil || len(tasks) == 0 {
		return err
	}
	batch := make([]observability.RunCompletion, 0, len(tasks))
	for _, task := range tasks {
		if end, ok := durableChatEnd(task.Status, task.CompletedAt.Sub(task.CreatedAt)); ok {
			end.Resumed = task.CreatedAt.Before(a.runtimeStarted) && !task.CompletedAt.Before(a.runtimeStarted)
			batch = append(batch, observability.RunCompletion{ID: task.ID, At: task.CompletedAt, End: end})
		}
	}
	return writer.ReconcileRuns(ctx, batch)
}
