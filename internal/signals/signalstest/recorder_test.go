package signalstest

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
)

var fixed = time.Date(2026, 12, 12, 14, 0, 0, 0, time.UTC)

func chat(run string) signals.Correlation {
	return signals.Correlation{RunID: run, Operation: signals.OperationChat}
}

func TestRecorderKeepsEntriesInOrder(t *testing.T) {
	t.Parallel()

	now := fixed
	rec := New(t, func() time.Time { now = now.Add(time.Second); return now })
	ctx := signals.WithCorrelation(t.Context(), chat("r_1"))

	rec.Record(ctx, signals.RunStarted{})
	rec.Record(ctx, signals.RunEnded{Outcome: signals.OutcomeCancelled, Wall: time.Second})

	assert.Equal(t, []signals.Name{signals.NameRunStarted, signals.NameRunEnded}, rec.Names())
	assert.Equal(t, []signals.Entry{
		{Time: fixed.Add(time.Second), Correlation: chat("r_1"), Event: signals.RunStarted{}},
		{Time: fixed.Add(2 * time.Second), Correlation: chat("r_1"), Event: signals.RunEnded{Outcome: signals.OutcomeCancelled, Wall: time.Second}},
	}, rec.Entries())

	assert.Equal(t, []signals.RunEnded{{Outcome: signals.OutcomeCancelled, Wall: time.Second}}, Of[signals.RunEnded](rec))
	assert.Empty(t, Of[signals.AttemptEnded](rec))

	// The caller owns what Entries returns.
	rec.Entries()[0] = signals.Entry{}
	assert.Equal(t, signals.NameRunStarted, rec.Entries()[0].Event.Name())
}

func TestRecorderDefaultsToTheWallClock(t *testing.T) {
	t.Parallel()

	rec := New(t, nil)
	before := time.Now().UTC()
	rec.Record(t.Context(), signals.LaunchStarted{})

	got := rec.Entries()[0].Time
	assert.Equal(t, time.UTC, got.Location())
	assert.False(t, got.Before(before.Truncate(time.Second)))
}

func TestRecorderIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	rec := New(t, func() time.Time { return fixed })
	const producers, each = 8, 200
	var wg sync.WaitGroup
	for p := range producers {
		wg.Go(func() {
			ctx := signals.WithCorrelation(t.Context(), chat(fmt.Sprintf("r_%d", p)))
			for range each {
				rec.Record(ctx, signals.RunStateChanged{State: signals.RunExecuting})
				_ = rec.Names()
			}
		})
	}
	wg.Wait()

	assert.Len(t, rec.Entries(), producers*each)
}

// fakeTB records what a Recorder reports to its test.
type fakeTB struct {
	testing.TB
	cleanups []func()
	errors   []string
}

func (f *fakeTB) Helper()           {}
func (f *fakeTB) Cleanup(fn func()) { f.cleanups = append(f.cleanups, fn) }
func (f *fakeTB) Errorf(format string, args ...any) {
	f.errors = append(f.errors, fmt.Sprintf(format, args...))
}
func (f *fakeTB) finish() {
	for _, fn := range f.cleanups {
		fn()
	}
}

// A producer test that uses the recorder fails when the producer records an
// event that breaks the contract, without asserting it itself.
func TestRecorderReportsInvalidEventsWhenTheTestEnds(t *testing.T) {
	t.Parallel()

	tb := &fakeTB{TB: t}
	rec := New(tb, func() time.Time { return fixed })
	rec.Record(t.Context(), signals.LaunchStarted{})
	rec.Record(t.Context(), signals.RunStarted{}) // no run in the context
	rec.Record(t.Context(), signals.LaunchEnded{Outcome: "fine"})
	require.Empty(t, tb.errors, "nothing is reported before the test ends")

	tb.finish()

	assert.Equal(t, []string{
		"recorded event breaks the contract: signals: run.started: context has no run id or run operation",
		"recorded event breaks the contract: signals: app.launch.ended: outcome is not set or unknown",
	}, tb.errors)
}

func TestDepsListsNonStandardDependencies(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{"manifold/internal/signals"}, Deps(t, "manifold/internal/signals"))
	assert.Contains(t, Deps(t, "."), "manifold/internal/signals/signalstest")
}
