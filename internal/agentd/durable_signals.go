package agentd

import (
	"context"
	"time"

	"manifold/internal/durable"
	"manifold/internal/observability"
	"manifold/internal/signals"
)

// The durable store owns terminality. The handler's return alone cannot
// distinguish a successful commit from suspension, retry or a lost lease.
func (a *app) observeDurableChat(ctx context.Context, task durable.Task, status durable.TaskStatus) {
	if a.recorder == nil || task.ParentTaskID != "" || task.Name != durableChatRunTaskName || task.Queue != durableChatQueue {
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
		if event, ok := durableChatEnd(status, task.Attempt, time.Since(task.CreatedAt)); ok {
			// Only the first uninterrupted claim has a complete timing split.
			// Later attempts may include sleep, retry backoff or input waits.
			if tc, ok := durable.FromContext(ctx); ok && task.Attempt == 1 && tc.Run.TaskID == task.ID && tc.Run.Attempt == task.Attempt && !task.CreatedAt.IsZero() {
				if delay := tc.Run.StartedAt.Sub(task.CreatedAt); delay >= 0 && delay <= event.Wall {
					event.QueueWait = delay
					event.Active = event.Wall - delay
				}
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

func durableChatEnd(status durable.TaskStatus, attempt int, wall time.Duration) (signals.RunEnded, bool) {
	event := signals.RunEnded{Wall: max(0, wall), Resumed: attempt > 1}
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
		if end, ok := durableChatEnd(task.Status, task.Attempt, task.CompletedAt.Sub(task.CreatedAt)); ok {
			batch = append(batch, observability.RunCompletion{ID: task.ID, At: task.CompletedAt, End: end})
		}
	}
	return writer.ReconcileRuns(ctx, batch)
}
