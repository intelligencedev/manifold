package agentd

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"manifold/internal/signals"
)

// Only the accepted root owns its terminal event. Nested invocations and
// durable workers share its correlation but have separate lifetimes.
func (a *app) startChatObservation(ctx context.Context, id string) func(signals.ResponseMode, error) {
	c := signals.CorrelationFrom(ctx)
	if a.recorder == nil || id == "" || c.RunID != id || c.TaskID != "" {
		return func(signals.ResponseMode, error) {}
	}
	a.liveChats.Add(1)
	var ended atomic.Bool
	start := time.Now()
	a.recorder.Record(ctx, signals.RunStarted{})
	return func(mode signals.ResponseMode, err error) {
		if !ended.CompareAndSwap(false, true) {
			return
		}
		a.liveChats.Add(-1)
		elapsed := time.Since(start)
		event := signals.RunEnded{Mode: mode, Wall: elapsed, Active: elapsed, Outcome: signals.OutcomeSuccess}
		switch {
		case errors.Is(err, context.Canceled):
			event.Outcome = signals.OutcomeCancelled
		case errors.Is(err, context.DeadlineExceeded):
			event.Outcome = signals.OutcomeTimeout
		case err != nil:
			event.Outcome = signals.OutcomeFailed
			event.Error = signals.ErrUnknown
		}
		a.power.annotate(start, &event)
		a.recorder.Record(ctx, event)
	}
}
