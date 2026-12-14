package rollup

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

// clock is the controlled time of a scenario.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time          { return c.now }
func (c *clock) advance(d time.Duration) { c.now = c.now.Add(d) }

var fixtureStart = time.Date(2026, 12, 12, 14, 0, 0, 0, time.UTC)

// producer plays the parts that record signals during a chat turn: the run
// coordinator, a provider client and the UI. It records the way production
// code must: correlation in the context, one event per lifecycle point.
type producer struct {
	rec   signals.Recorder
	clock *clock
}

func newProducer(t *testing.T) (*producer, *signalstest.Recorder) {
	t.Helper()
	c := &clock{now: fixtureStart}
	rec := signalstest.New(t, c.Now)
	return &producer{rec: rec, clock: c}, rec
}

func (p *producer) accept(ctx context.Context, run string) context.Context {
	ctx = signals.WithCorrelation(ctx, signals.Correlation{RunID: run, Operation: signals.OperationChat})
	p.rec.Record(ctx, signals.RunStarted{})
	return ctx
}

func attempt(call string, try int) signals.AttemptRef {
	return signals.AttemptRef{
		Call: call, Try: try, Provider: signals.ProviderOpenAI, Slot: signals.SlotPrimary,
		Billing: signals.BillingMetered, Model: "model-a", Streamed: true,
	}
}

func measured(input, output int64) signals.Usage {
	return signals.Usage{State: signals.UsageMeasured, Input: input, Output: output}
}

// call sends one provider request that takes d and ends as given.
func (p *producer) call(ctx context.Context, ref signals.AttemptRef, d time.Duration, end signals.AttemptEnded) {
	p.rec.Record(ctx, signals.AttemptStarted{Attempt: ref})
	p.clock.advance(d)
	end.Attempt, end.Duration = ref, d
	p.rec.Record(ctx, end)
}

func (p *producer) end(ctx context.Context, outcome signals.Outcome, mode signals.ResponseMode, wall time.Duration) {
	p.rec.Record(ctx, signals.RunEnded{Outcome: outcome, Mode: mode, Wall: wall, Active: wall})
}

func summarize(rec *signalstest.Recorder, window Interval) *Summary {
	s := NewSummary(window)
	for _, e := range rec.Entries() {
		s.Apply(e)
	}
	return s
}

func TestStreamedTurnThatSucceeds(t *testing.T) {
	t.Parallel()
	p, rec := newProducer(t)

	ctx := p.accept(t.Context(), "r_1")
	p.rec.Record(ctx, signals.RunStateChanged{State: signals.RunQueued})
	p.clock.advance(200 * time.Millisecond)
	p.rec.Record(ctx, signals.RunStateChanged{State: signals.RunExecuting})

	ref := attempt("call_1", 1)
	p.rec.Record(ctx, signals.AttemptStarted{Attempt: ref})
	p.clock.advance(600 * time.Millisecond)
	p.rec.Record(ctx, signals.AttemptFirstContent{Attempt: ref, Duration: 600 * time.Millisecond})
	p.rec.Record(ctx, signals.RunFirstVisible{Duration: 850 * time.Millisecond, Mode: signals.ModeStreamed})
	p.clock.advance(2 * time.Second)
	p.rec.Record(ctx, signals.AttemptEnded{
		Attempt: ref, Outcome: signals.OutcomeSuccess, Duration: 2600 * time.Millisecond,
		Usage:       signals.Usage{State: signals.UsageMeasured, Input: 1200, Output: 300, Cached: 1000, Reasoning: 120},
		Composition: signals.Composition{Estimated: true, ToolSchemas: 700, FreshToolResults: 90, SavedToolResults: 400},
	})
	p.rec.Record(ctx, signals.RunEnded{
		Outcome: signals.OutcomeSuccess, Mode: signals.ModeStreamed,
		Wall: 2800 * time.Millisecond, Active: 2600 * time.Millisecond, QueueWait: 200 * time.Millisecond,
	})

	assert.Equal(t, []signals.Name{
		signals.NameRunStarted, signals.NameRunStateChanged, signals.NameRunStateChanged,
		signals.NameAttemptStarted, signals.NameAttemptFirstContent, signals.NameRunFirstVisible,
		signals.NameAttemptEnded, signals.NameRunEnded,
	}, rec.Names())
	for _, e := range rec.Entries() {
		assert.Equal(t, "r_1", e.Correlation.RunID, "every event of the turn carries its run")
	}

	s := summarize(rec, Interval{})
	assert.Equal(t, uint64(1), s.RunsStarted)
	assert.Equal(t, map[signals.Outcome]uint64{signals.OutcomeSuccess: 1}, s.RunsEnded)
	assert.Equal(t, map[signals.ResponseMode]uint64{signals.ModeStreamed: 1}, s.RunsEndedByMode)
	rate, ok := s.SuccessRate()
	assert.True(t, ok)
	assert.InDelta(t, 1.0, rate, 1e-9)
	assert.Zero(t, s.Active())
	assert.Zero(t, s.Waiting())

	assert.Equal(t, map[signals.Outcome]uint64{signals.OutcomeSuccess: 1}, s.AttemptsEnded)
	assert.Equal(t, UsageTotals{
		Measured:         Tokens{Input: 1200, Output: 300, Cached: 1000, Reasoning: 120},
		MeasuredAttempts: 1,
	}, s.Usage, "cached and reasoning are annotations; the request estimate changes nothing")

	// The two first-response clocks stay separate quantities.
	assert.Equal(t, uint64(1), s.FirstVisible[signals.ModeStreamed].Count)
	assert.InDelta(t, 0.85, s.FirstVisible[signals.ModeStreamed].Sum, 1e-9)
	assert.Equal(t, uint64(1), s.FirstContent.Count)
	assert.InDelta(t, 0.6, s.FirstContent.Sum, 1e-9)

	// Wall, execution and queue wait are tracked apart.
	assert.InDelta(t, 2.8, s.Wall.Sum, 1e-9)
	assert.InDelta(t, 2.6, s.Execution.Sum, 1e-9)
	assert.InDelta(t, 0.2, s.QueueWait.Sum, 1e-9)
	assert.Zero(t, s.HumanWait.Sum)
	assert.Zero(t, s.HumanWait.Count)
	assert.EqualValues(t, 1, s.QueueWait.Count)

	// The estimate stays with its attempt.
	require.Len(t, s.Attempts, 1)
	assert.Equal(t, int64(700), s.Attempts[0].Ended.Composition.ToolSchemas)
	assert.Equal(t, "r_1", s.Attempts[0].Correlation.RunID)
	assert.Zero(t, s.Duplicates)
	assert.Zero(t, s.Invalid)
}

func TestFailedAttemptFollowedByRetry(t *testing.T) {
	t.Parallel()
	p, rec := newProducer(t)

	ctx := p.accept(t.Context(), "r_1")
	// The first try times out. The provider still bills what it read.
	p.call(ctx, attempt("call_1", 1), 15*time.Second, signals.AttemptEnded{
		Outcome: signals.OutcomeTimeout, Error: signals.ErrProviderTimeout, Retryable: true,
		Usage: measured(100, 0),
	})
	// The retry is the same call and the same run.
	p.call(ctx, attempt("call_1", 2), 3*time.Second, signals.AttemptEnded{
		Outcome: signals.OutcomeSuccess, Usage: measured(100, 20),
	})
	p.end(ctx, signals.OutcomeSuccess, signals.ModeStreamed, 18*time.Second)

	s := summarize(rec, Interval{})
	assert.Equal(t, uint64(1), s.RunsStarted, "a retry never starts another run")
	assert.Equal(t, map[signals.Outcome]uint64{signals.OutcomeSuccess: 1}, s.RunsEnded)
	rate, ok := s.SuccessRate()
	assert.True(t, ok)
	assert.InDelta(t, 1.0, rate, 1e-9, "the run succeeded; the attempt error is not a run failure")

	assert.Equal(t, map[signals.Outcome]uint64{
		signals.OutcomeTimeout: 1,
		signals.OutcomeSuccess: 1,
	}, s.AttemptsEnded, "each try ends exactly once")
	assert.Equal(t, uint64(2), s.AttemptSeconds.Count)
	assert.Equal(t, Tokens{Input: 200, Output: 20}, s.Usage.Measured, "the billable failure is counted, once")
	assert.Equal(t, uint64(2), s.Usage.MeasuredAttempts)

	ended := signalstest.Of[signals.AttemptEnded](rec)
	require.Len(t, ended, 2)
	assert.Equal(t, signals.RecoverOpenModelSettings, ended[0].Error.RecoveryAction())
}

func TestCancelledTurn(t *testing.T) {
	t.Parallel()
	p, rec := newProducer(t)

	ctx := p.accept(t.Context(), "r_1")
	p.call(ctx, attempt("call_1", 1), time.Second, signals.AttemptEnded{Outcome: signals.OutcomeCancelled})
	p.rec.Record(ctx, signals.RunEnded{Outcome: signals.OutcomeCancelled, Wall: time.Second, Active: time.Second})

	s := summarize(rec, Interval{})
	assert.Equal(t, map[signals.Outcome]uint64{signals.OutcomeCancelled: 1}, s.RunsEnded)
	assert.Equal(t, uint64(1), s.Ended())
	_, ok := s.SuccessRate()
	assert.False(t, ok, "only a cancellation: there is no rate to show")
	assert.Zero(t, s.Active(), "a cancelled run is over")
	assert.Empty(t, s.RunsEndedByMode, "it ended before it answered")
	assert.Equal(t, map[signals.Outcome]uint64{signals.OutcomeCancelled: 1}, s.AttemptsEnded)
	assert.Equal(t, uint64(1), s.Usage.UnavailableAttempts)
}

func TestMissingUsageIsNotZeroUsage(t *testing.T) {
	t.Parallel()
	p, rec := newProducer(t)

	ctx := p.accept(t.Context(), "r_1")
	p.call(ctx, attempt("call_1", 1), time.Second, signals.AttemptEnded{Outcome: signals.OutcomeSuccess})
	p.call(ctx, attempt("call_2", 1), time.Second, signals.AttemptEnded{
		Outcome: signals.OutcomeSuccess, Usage: measured(0, 0),
	})
	p.call(ctx, attempt("call_3", 1), time.Second, signals.AttemptEnded{
		Outcome: signals.OutcomeSuccess, Usage: signals.Usage{State: signals.UsageEstimated, Input: 50, Output: 5},
	})
	p.end(ctx, signals.OutcomeSuccess, signals.ModeStreamed, 3*time.Second)

	s := summarize(rec, Interval{})
	assert.Equal(t, UsageTotals{
		Estimated:           Tokens{Input: 50, Output: 5},
		MeasuredAttempts:    1,
		EstimatedAttempts:   1,
		UnavailableAttempts: 1,
	}, s.Usage, "measured zero, estimated and missing are three different things")

	require.Len(t, s.Attempts, 3)
	assert.Equal(t, signals.UsageUnavailable, s.Attempts[0].Ended.Usage.Kind())
	assert.False(t, s.Attempts[0].Ended.Composition.Estimated, "no request estimate was made: missing, not zero")
}

func TestDelegatedAndReplayedWorkNeverMovesRootTotals(t *testing.T) {
	t.Parallel()
	p, rec := newProducer(t)

	root := p.accept(t.Context(), "r_1")
	p.call(root, attempt("call_1", 1), time.Second, signals.AttemptEnded{Outcome: signals.OutcomeSuccess, Usage: measured(100, 20)})

	// A delegated agent works under the same run, as its own task.
	c := signals.CorrelationFrom(root)
	c.TaskID = "t_child"
	child := signals.WithCorrelation(root, c)
	childRef := attempt("call_2", 1)
	childRef.Slot = signals.SlotSpecialist
	p.call(child, childRef, time.Second, signals.AttemptEnded{Outcome: signals.OutcomeSuccess, Usage: measured(40, 10)})

	// A replayed checkpoint reports the stored result of call_1 again, and a
	// reconnect and an at-least-once queue deliver the run events again.
	p.rec.Record(root, signals.AttemptEnded{Attempt: attempt("call_1", 1), Outcome: signals.OutcomeSuccess, Usage: measured(100, 20), Duration: time.Second})
	p.rec.Record(root, signals.RunStarted{})
	p.end(root, signals.OutcomeSuccess, signals.ModeStreamed, 2*time.Second)
	p.end(root, signals.OutcomeFailed, "", 9*time.Second)

	s := summarize(rec, Interval{})
	assert.Equal(t, uint64(1), s.RunsStarted)
	assert.Equal(t, map[signals.Outcome]uint64{signals.OutcomeSuccess: 1}, s.RunsEnded, "the first terminal transition stands")
	assert.Equal(t, Tokens{Input: 140, Output: 30}, s.Usage.Measured, "the delegated call counts once; the replay adds nothing")
	assert.Equal(t, uint64(2), s.Usage.MeasuredAttempts)
	assert.Equal(t, uint64(3), s.Duplicates)
	assert.Equal(t, uint64(1), s.Wall.Count)
}

// The fixed-window fixture the dashboard is later checked against: 8
// successes, 1 failure, 1 timeout, 2 cancellations and 1 run still active.
func TestGoldenWindow(t *testing.T) {
	t.Parallel()
	p, rec := newProducer(t)

	outcomes := []signals.Outcome{
		signals.OutcomeSuccess, signals.OutcomeSuccess, signals.OutcomeSuccess, signals.OutcomeSuccess,
		signals.OutcomeSuccess, signals.OutcomeSuccess, signals.OutcomeSuccess, signals.OutcomeSuccess,
		signals.OutcomeFailed, signals.OutcomeTimeout, signals.OutcomeCancelled, signals.OutcomeCancelled,
	}
	for i, outcome := range outcomes {
		ctx := p.accept(t.Context(), signals.NewID("r"))
		p.clock.advance(time.Duration(i+1) * time.Second)
		mode := signals.ResponseMode("")
		if outcome == signals.OutcomeSuccess {
			mode = signals.ModeStreamed
		}
		p.end(ctx, outcome, mode, time.Duration(i+1)*time.Second)
	}
	active := p.accept(t.Context(), "r_active")
	p.rec.Record(active, signals.RunStateChanged{State: signals.RunWaitingHuman})

	// Two measured attempts, one duplicate delivery and one unmetered attempt.
	p.call(active, attempt("call_a", 1), time.Second, signals.AttemptEnded{Outcome: signals.OutcomeSuccess, Usage: measured(100, 20)})
	p.call(active, attempt("call_b", 1), time.Second, signals.AttemptEnded{Outcome: signals.OutcomeSuccess, Usage: measured(40, 10)})
	p.rec.Record(active, signals.AttemptEnded{Attempt: attempt("call_b", 1), Outcome: signals.OutcomeSuccess, Usage: measured(40, 10)})
	p.call(active, attempt("call_c", 1), time.Second, signals.AttemptEnded{Outcome: signals.OutcomeSuccess})

	window := Interval{Start: fixtureStart, End: fixtureStart.Add(time.Hour)}
	s := summarize(rec, window)

	assert.Equal(t, uint64(13), s.RunsStarted)
	assert.Equal(t, uint64(12), s.Ended())
	rate, ok := s.SuccessRate()
	require.True(t, ok)
	assert.InDelta(t, 0.80, rate, 1e-9, "8 of 8 + 1 + 1")
	assert.Equal(t, uint64(2), s.RunsEnded[signals.OutcomeCancelled])
	assert.Equal(t, 1, s.Active())
	assert.Equal(t, 1, s.Waiting())

	assert.Equal(t, Tokens{Input: 140, Output: 30}, s.Usage.Measured)
	assert.Equal(t, uint64(2), s.Usage.MeasuredAttempts)
	assert.Equal(t, uint64(1), s.Usage.UnavailableAttempts, "the unmetered attempt is explicitly missing")
	assert.Equal(t, uint64(1), s.Duplicates)

	_, ok = s.Wall.Quantile(0.95)
	assert.False(t, ok, "twelve runs are too few for a p95")
	median, ok := s.Wall.Quantile(0.5)
	require.True(t, ok)
	assert.Equal(t, uint64(12), median.Samples)
}

// Runs are counted by finish time, in half-open windows: a run that started
// in one hour and ended in the next belongs to the next, once.
func TestRunsAreCountedByFinishTimeInHalfOpenWindows(t *testing.T) {
	t.Parallel()
	p, rec := newProducer(t)

	ctx := p.accept(t.Context(), "r_1") // 14:00
	p.clock.advance(time.Hour)          // 15:00, exactly on the boundary
	p.call(ctx, attempt("call_1", 1), 0, signals.AttemptEnded{Outcome: signals.OutcomeSuccess, Usage: measured(10, 1)})
	p.end(ctx, signals.OutcomeSuccess, signals.ModeStreamed, time.Hour)

	first := summarize(rec, Interval{Start: fixtureStart, End: fixtureStart.Add(time.Hour)})
	second := summarize(rec, Interval{Start: fixtureStart.Add(time.Hour), End: fixtureStart.Add(2 * time.Hour)})

	assert.Equal(t, uint64(1), first.RunsStarted)
	assert.Zero(t, first.Ended())
	assert.Zero(t, first.Usage.MeasuredAttempts)
	_, ok := first.SuccessRate()
	assert.False(t, ok)

	assert.Zero(t, second.RunsStarted)
	assert.Equal(t, uint64(1), second.Ended())
	assert.Equal(t, Tokens{Input: 10, Output: 1}, second.Usage.Measured)

	// Whatever the window, the gauges follow every entry.
	assert.Zero(t, first.Active())
	assert.Zero(t, second.Active())
}

func TestGaugesFollowRunState(t *testing.T) {
	t.Parallel()
	p, rec := newProducer(t)
	state := func(ctx context.Context, s signals.RunState) {
		p.rec.Record(ctx, signals.RunStateChanged{State: s})
	}

	a := p.accept(t.Context(), "r_a")
	b := p.accept(t.Context(), "r_b")
	c := p.accept(t.Context(), "r_c")
	s := summarize(rec, Interval{})
	assert.Equal(t, 3, s.Active())
	assert.Zero(t, s.Waiting(), "an accepted run executes until it says it waits")

	state(a, signals.RunQueued)
	state(b, signals.RunWaitingHuman)
	s = summarize(rec, Interval{})
	assert.Equal(t, 3, s.Active())
	assert.Equal(t, 2, s.Waiting())

	state(a, signals.RunExecuting)
	p.end(b, signals.OutcomeCancelled, "", 0)
	state(b, signals.RunExecuting) // arrives late, after the end
	p.end(c, signals.OutcomeSuccess, signals.ModeToolOnly, 0)
	s = summarize(rec, Interval{})
	assert.Equal(t, 1, s.Active())
	assert.Zero(t, s.Waiting())
	assert.Equal(t, uint64(1), s.RunsEndedByMode[signals.ModeToolOnly], "tool-only runs are reported apart")

	// A run first seen through its state still counts as active.
	later := signals.WithCorrelation(t.Context(), signals.Correlation{RunID: "r_d", Operation: signals.OperationChat})
	state(later, signals.RunQueued)
	s = summarize(rec, Interval{})
	assert.Equal(t, 2, s.Active())
	assert.Equal(t, 1, s.Waiting())
	assert.Equal(t, uint64(3), s.RunsStarted)

	// An end without a recorded start ends nothing that is active.
	p.end(signals.WithCorrelation(t.Context(), signals.Correlation{RunID: "r_e", Operation: signals.OperationChat}), signals.OutcomeFailed, "", 0)
	s = summarize(rec, Interval{})
	assert.Equal(t, 2, s.Active())
	assert.Equal(t, uint64(3), s.Ended())
}

func TestResumedRunsStayOutOfLatency(t *testing.T) {
	t.Parallel()
	p, rec := newProducer(t)

	ctx := p.accept(t.Context(), "r_1")
	p.rec.Record(ctx, signals.RunEnded{
		Outcome: signals.OutcomeSuccess, Mode: signals.ModeNonStream,
		Wall: 9 * time.Hour, Active: time.Minute, Resumed: true, Interrupted: 8 * time.Hour,
	})
	ctx = p.accept(t.Context(), "r_2")
	p.rec.Record(ctx, signals.RunFirstVisible{Duration: 2 * time.Second, Mode: signals.ModeNonStream})
	p.rec.Record(ctx, signals.RunFirstVisible{Duration: 9 * time.Second, Mode: signals.ModeNonStream})
	p.end(ctx, signals.OutcomeSuccess, signals.ModeNonStream, 4*time.Second)

	s := summarize(rec, Interval{})
	assert.Equal(t, uint64(2), s.Ended(), "a resumed run is still an ended run")
	assert.Equal(t, uint64(1), s.RunsResumed)
	assert.Equal(t, uint64(1), s.Wall.Count, "its nine hours are not a latency sample")
	assert.InDelta(t, 4.0, s.Wall.Sum, 1e-9)

	assert.Nil(t, s.FirstVisible[signals.ModeStreamed], "nonstream runs are a separate series")
	assert.Equal(t, uint64(1), s.FirstVisible[signals.ModeNonStream].Count, "first visible is recorded once per run")
	assert.InDelta(t, 2.0, s.FirstVisible[signals.ModeNonStream].Sum, 1e-9)
}

func TestLaunchAndSetup(t *testing.T) {
	t.Parallel()
	c := &clock{now: fixtureStart}
	rec := signalstest.New(t, c.Now)
	ctx := signals.WithCorrelation(t.Context(), signals.Correlation{Operation: signals.OperationLaunch})

	// Startup is recorded with no run, no database and no provider.
	rec.Record(ctx, signals.LaunchStarted{})
	rec.Record(ctx, signals.LaunchPhaseEnded{Phase: signals.PhaseSettings, Duration: 20 * time.Millisecond, Outcome: signals.OutcomeSuccess})
	rec.Record(ctx, signals.LaunchPhaseEnded{Phase: signals.PhaseLocalDatabase, Duration: 300 * time.Millisecond, Outcome: signals.OutcomeFailed, Error: signals.ErrStorageBusy})
	rec.Record(ctx, signals.LaunchEnded{Duration: 400 * time.Millisecond, Outcome: signals.OutcomeFailed, Error: signals.ErrStorageBusy})

	setup := signals.WithCorrelation(t.Context(), signals.Correlation{Operation: signals.OperationSetup})
	rec.Record(setup, signals.SetupStepEnded{Step: signals.StepConnection, Duration: 5 * time.Second, Outcome: signals.OutcomeTimeout, Error: signals.ErrNetworkUnreachable, Retryable: true})
	rec.Record(setup, signals.SetupStepEnded{Step: signals.StepConnection, Duration: time.Second, Outcome: signals.OutcomeSuccess})
	rec.Record(setup, signals.SetupStepEnded{Step: signals.StepActivation, Duration: time.Second, Outcome: signals.OutcomeSuccess})

	s := summarize(rec, Interval{})
	assert.Equal(t, uint64(1), s.LaunchesStarted)
	assert.Equal(t, map[signals.Outcome]uint64{signals.OutcomeFailed: 1}, s.LaunchesEnded)
	assert.InDelta(t, 0.4, s.LaunchSeconds.Sum, 1e-9)
	assert.Equal(t, uint64(1), s.PhaseSeconds[signals.PhaseSettings].Count)
	assert.InDelta(t, 0.3, s.PhaseSeconds[signals.PhaseLocalDatabase].Sum, 1e-9)

	assert.Equal(t, map[signals.SetupStep]map[signals.Outcome]uint64{
		signals.StepConnection: {signals.OutcomeTimeout: 1, signals.OutcomeSuccess: 1},
		signals.StepActivation: {signals.OutcomeSuccess: 1},
	}, s.SetupSteps, "each try of a step is counted")
	assert.Equal(t, uint64(2), s.SetupSeconds[signals.StepConnection].Count)

	assert.Zero(t, s.RunsStarted, "launch and setup are not runs")
	assert.Zero(t, s.Ended())

	// Outside the window nothing of it is counted.
	later := summarize(rec, Interval{Start: fixtureStart.Add(time.Hour), End: fixtureStart.Add(2 * time.Hour)})
	assert.Zero(t, later.LaunchesStarted)
	assert.Empty(t, later.LaunchesEnded)
	assert.Empty(t, later.SetupSteps)
	assert.Empty(t, later.PhaseSeconds)
}

func TestInvalidEntriesAreCountedAndIgnored(t *testing.T) {
	t.Parallel()

	s := NewSummary(Interval{})
	s.Apply(signals.Entry{})
	s.Apply(signals.Entry{Time: fixtureStart, Event: signals.RunStarted{}})
	s.Apply(signals.Entry{
		Time:        fixtureStart,
		Correlation: signals.Correlation{RunID: "r_1", Operation: signals.OperationChat},
		Event:       signals.RunEnded{Outcome: "great"},
	})

	assert.Equal(t, uint64(3), s.Invalid)
	assert.Zero(t, s.RunsStarted)
	assert.Zero(t, s.Ended())
	assert.Zero(t, s.Active())
}

func TestHostSleepObservations(t *testing.T) {
	t.Parallel()
	summary := NewSummary(Interval{})
	for _, event := range []signals.Event{signals.WakeObserved{}, signals.SleepStarted{}, signals.WakeObserved{Duration: 3 * time.Minute}} {
		summary.Apply(signals.Entry{Time: fixtureStart, Event: event})
	}
	require.Zero(t, summary.Invalid)
	require.EqualValues(t, 1, summary.SleepStarts)
	require.EqualValues(t, 2, summary.Wakes)
	require.EqualValues(t, 1, summary.SleepSeconds.Count)
	require.Equal(t, 180.0, summary.SleepSeconds.Sum)
}

func TestWindowEventsCountOnlyInsideWindow(t *testing.T) {
	t.Parallel()
	summary := NewSummary(Interval{Start: fixtureStart, End: fixtureStart.Add(time.Hour)})
	for _, e := range []signals.Event{signals.WindowHidden{}, signals.WindowShown{}, signals.LaunchForwarded{}, signals.TrayUnavailable{}, signals.ShutdownStarted{}} {
		for _, offset := range []time.Duration{-time.Second, 0, time.Hour} {
			summary.Apply(signals.Entry{Time: fixtureStart.Add(offset), Event: e})
		}
	}
	require.Zero(t, summary.Invalid)
	require.EqualValues(t, 1, summary.Shows)
	require.EqualValues(t, 1, summary.Hides)
	require.EqualValues(t, 1, summary.Handoffs)
	require.EqualValues(t, 1, summary.TrayFailures)
	require.EqualValues(t, 1, summary.ShutdownsStarted)
}
