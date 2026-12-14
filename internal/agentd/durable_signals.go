package agentd

import (
	"context"
	"time"

	"manifold/internal/durable"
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
		event := signals.RunEnded{Wall: max(0, time.Since(task.CreatedAt)), Resumed: task.Attempt > 1}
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
			return
		}
		a.recorder.Record(ctx, event)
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
