package signals

import (
	"context"
	"sync"
	"time"
)

// Launch owns the root span from process entry through the first interactive
// frame. A failed required phase ends it before startup unwinds.
type Launch struct {
	recorder Recorder
	started  time.Time
	root     Correlation
	once     sync.Once
}

type launchKey struct{}

// NewLaunch records one launch. An unset start time defaults to now.
func NewLaunch(r Recorder, started time.Time) *Launch {
	if started.IsZero() {
		started = time.Now()
	}
	l := &Launch{recorder: OrDiscard(r), started: started, root: Correlation{}.ChildSpan()}
	l.recorder.Record(WithCorrelation(context.Background(), l.root), LaunchStarted{})
	return l
}

// Context scopes startup instrumentation to the given initialization call.
func (l *Launch) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, launchKey{}, l)
}

// StartLaunchPhase times a required step. A nonempty error code terminates
// startup. Callers outside the launch lifecycle have no active phase.
func StartLaunchPhase(ctx context.Context, phase LaunchPhase) func(ErrorCode) {
	l, _ := ctx.Value(launchKey{}).(*Launch)
	if l == nil {
		return func(ErrorCode) {}
	}
	start := time.Now()
	child := WithCorrelation(ctx, l.root.ChildSpan())
	var once sync.Once
	return func(code ErrorCode) {
		once.Do(func() {
			event := LaunchPhaseEnded{Phase: phase, Duration: time.Since(start), Outcome: OutcomeSuccess, Error: code}
			if code != "" {
				event.Outcome = OutcomeFailed
			}
			l.recorder.Record(child, event)
			if code != "" {
				l.End(code)
			}
		})
	}
}

// End records the first failure or the first displayed interactive frame.
func (l *Launch) End(code ErrorCode) {
	l.once.Do(func() {
		e := LaunchEnded{Duration: time.Since(l.started), Outcome: OutcomeSuccess, Error: code}
		if code != "" {
			e.Outcome = OutcomeFailed
		}
		l.recorder.Record(WithCorrelation(context.Background(), l.root), e)
	})
}
