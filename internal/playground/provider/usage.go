package provider

import (
	"context"
	"sync"

	"manifold/internal/signals"
)

// MeterTokens returns a context that counts the tokens of every model call made
// with it, and a function giving the input and output total. The total is zero
// unless the provider reported counts for every successful call, so a partial
// or estimated figure is never shown as measured.
func MeterTokens(ctx context.Context) (context.Context, func() int) {
	meter := &tokenMeter{next: signals.RecorderFrom(ctx)}
	return signals.WithRecorder(ctx, meter), meter.total
}

type tokenMeter struct {
	next signals.Recorder

	mu         sync.Mutex
	tokens     int
	unmeasured bool
}

// Record counts finished calls and passes every event on.
func (m *tokenMeter) Record(ctx context.Context, event signals.Event) {
	if ended, ok := event.(signals.AttemptEnded); ok {
		m.mu.Lock()
		switch {
		case ended.Usage.State == signals.UsageMeasured:
			m.tokens += int(ended.Usage.Input + ended.Usage.Output)
		case ended.Outcome == signals.OutcomeSuccess:
			m.unmeasured = true
		}
		m.mu.Unlock()
	}
	if m.next != nil {
		m.next.Record(ctx, event)
	}
}

func (m *tokenMeter) total() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.unmeasured {
		return 0
	}
	return m.tokens
}
