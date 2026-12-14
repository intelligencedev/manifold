package signals

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	testTime = time.Date(2026, 12, 12, 14, 8, 31, 0, time.UTC)
	chatRun  = Correlation{RunID: "r_1", Operation: OperationChat}
	goodRef  = AttemptRef{
		Call: "call_1", Try: 1, Provider: ProviderOpenAI, Slot: SlotPrimary,
		Billing: BillingMetered, Model: "model-a", Streamed: true,
	}
)

func entry(c Correlation, e Event) Entry {
	return Entry{Time: testTime, Correlation: c, Event: e}
}

func TestValidateAcceptsWellFormedEvents(t *testing.T) {
	t.Parallel()

	tests := []Entry{
		entry(Correlation{}, LaunchStarted{}),
		entry(Correlation{Operation: OperationLaunch}, LaunchPhaseEnded{Phase: PhaseSettings, Outcome: OutcomeSuccess}),
		entry(Correlation{}, LaunchPhaseEnded{Phase: PhaseLocalDatabase, Outcome: OutcomeFailed, Error: ErrStorageCorrupt}),
		entry(Correlation{}, LaunchEnded{Duration: time.Second, Outcome: OutcomeSuccess}),
		entry(Correlation{Operation: OperationSetup}, SetupStepEnded{Step: StepConnection, Outcome: OutcomeTimeout, Error: ErrProviderTimeout, Retryable: true}),
		entry(chatRun, RunStarted{}),
		entry(chatRun, RunStateChanged{State: RunWaitingHuman}),
		entry(chatRun, RunFirstVisible{Duration: 400 * time.Millisecond, Mode: ModeStreamed}),
		entry(chatRun, RunEnded{Outcome: OutcomeSuccess, Mode: ModeStreamed, Wall: 3 * time.Second, Active: 2 * time.Second, QueueWait: time.Second}),
		entry(chatRun, RunEnded{Outcome: OutcomeCancelled, Wall: time.Second}),
		entry(chatRun, RunEnded{Outcome: OutcomeFailed, Error: ErrInterrupted, Wall: time.Hour, Resumed: true, Interrupted: 50 * time.Minute}),
		entry(chatRun, AttemptStarted{Attempt: goodRef}),
		entry(chatRun, AttemptFirstContent{Attempt: goodRef, Duration: 300 * time.Millisecond}),
		entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess, Usage: Usage{State: UsageMeasured, Input: 100, Output: 20, Cached: 60, Reasoning: 5}}),
		entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess, Usage: Usage{State: UsageUnavailable}}),
		entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeFailed, Error: ErrProviderRateLimited, Retryable: true}),
		entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess, Composition: Composition{Estimated: true, ToolSchemas: 900}}),
		// A provider call outside a run, such as model validation in setup.
		entry(Correlation{Operation: OperationSetup}, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess}),
	}
	for _, test := range tests {
		assert.NoError(t, Validate(test), "%s %+v", test.Event.Name(), test.Event)
	}
}

func TestValidateRejectsEventsThatBreakTheContract(t *testing.T) {
	t.Parallel()

	with := func(change func(*AttemptRef)) AttemptRef {
		ref := goodRef
		change(&ref)
		return ref
	}
	tests := []struct {
		name  string
		entry Entry
		want  error
	}{
		{"phase unknown", entry(Correlation{}, LaunchPhaseEnded{Phase: "warmup", Outcome: OutcomeSuccess}), errPhase},
		{"phase negative duration", entry(Correlation{}, LaunchPhaseEnded{Phase: PhaseSettings, Outcome: OutcomeSuccess, Duration: -1}), errDuration},
		{"negative sleep", entry(Correlation{}, WakeObserved{Duration: -time.Second}), errDuration},
		{"launch without outcome", entry(Correlation{}, LaunchEnded{}), errOutcome},
		{"launch success with error", entry(Correlation{}, LaunchEnded{Outcome: OutcomeSuccess, Error: ErrInternal}), errSuccessError},
		{"launch unknown error code", entry(Correlation{}, LaunchEnded{Outcome: OutcomeFailed, Error: "open /Users/x/db: permission denied"}), errErrorCode},
		{"step unknown", entry(Correlation{}, SetupStepEnded{Step: "guess", Outcome: OutcomeSuccess}), errStep},
		{"step success retryable", entry(Correlation{}, SetupStepEnded{Step: StepCommit, Outcome: OutcomeSuccess, Retryable: true}), errSuccessError},
		{"run without id", entry(Correlation{Operation: OperationChat}, RunStarted{}), errNoRun},
		{"run without operation", entry(Correlation{RunID: "r_1"}, RunStarted{}), errNoRun},
		{"launch is not a run", entry(Correlation{RunID: "r_1", Operation: OperationLaunch}, RunStarted{}), errNoRun},
		{"state unknown", entry(chatRun, RunStateChanged{State: "paused"}), errState},
		{"state without run", entry(Correlation{}, RunStateChanged{State: RunQueued}), errNoRun},
		{"first visible without mode", entry(chatRun, RunFirstVisible{}), errMode},
		{"first visible tool only", entry(chatRun, RunFirstVisible{Mode: ModeToolOnly}), errToolOnlyText},
		{"first visible negative", entry(chatRun, RunFirstVisible{Mode: ModeStreamed, Duration: -1}), errDuration},
		{"first visible without run", entry(Correlation{}, RunFirstVisible{Mode: ModeStreamed}), errNoRun},
		{"ended without run", entry(Correlation{}, RunEnded{Outcome: OutcomeSuccess, Mode: ModeStreamed}), errNoRun},
		{"ended without outcome", entry(chatRun, RunEnded{}), errOutcome},
		{"success without mode", entry(chatRun, RunEnded{Outcome: OutcomeSuccess}), errMode},
		{"unknown mode", entry(chatRun, RunEnded{Outcome: OutcomeFailed, Mode: "typed"}), errMode},
		{"active over wall", entry(chatRun, RunEnded{Outcome: OutcomeCancelled, Wall: time.Second, Active: 2 * time.Second}), errPartOverWall},
		{"negative wait", entry(chatRun, RunEnded{Outcome: OutcomeCancelled, Wall: time.Second, HumanWait: -1}), errDuration},
		{"interrupted not resumed", entry(chatRun, RunEnded{Outcome: OutcomeCancelled, Wall: time.Second, Interrupted: time.Second}), errInterrupted},
		{"attempt without call", entry(chatRun, AttemptStarted{Attempt: with(func(r *AttemptRef) { r.Call = "" })}), errCall},
		{"attempt call is text", entry(chatRun, AttemptStarted{Attempt: with(func(r *AttemptRef) { r.Call = "what is my password" })}), errCall},
		{"attempt try zero", entry(chatRun, AttemptStarted{Attempt: with(func(r *AttemptRef) { r.Try = 0 })}), errTry},
		{"attempt provider", entry(chatRun, AttemptStarted{Attempt: with(func(r *AttemptRef) { r.Provider = "https://api.example.invalid" })}), errProvider},
		{"attempt slot", entry(chatRun, AttemptStarted{Attempt: with(func(r *AttemptRef) { r.Slot = "" })}), errSlot},
		{"attempt billing", entry(chatRun, AttemptStarted{Attempt: with(func(r *AttemptRef) { r.Billing = "" })}), errBilling},
		{"attempt model is a path", entry(chatRun, AttemptStarted{Attempt: with(func(r *AttemptRef) { r.Model = "/Users/someone/models/m.gguf" })}), errModel},
		{"first content not streamed", entry(chatRun, AttemptFirstContent{Attempt: with(func(r *AttemptRef) { r.Streamed = false })}), errNotStreamed},
		{"first content negative", entry(chatRun, AttemptFirstContent{Attempt: goodRef, Duration: -1}), errDuration},
		{"ended bad ref", entry(chatRun, AttemptEnded{Attempt: with(func(r *AttemptRef) { r.Try = -3 }), Outcome: OutcomeSuccess}), errTry},
		{"ended no outcome", entry(chatRun, AttemptEnded{Attempt: goodRef}), errOutcome},
		{"usage state unknown", entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess, Usage: Usage{State: "guessed"}}), errUsageState},
		{"usage negative", entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess, Usage: Usage{State: UsageMeasured, Input: -1}}), errUsageNegative},
		{"usage unavailable with counts", entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess, Usage: Usage{Input: 10}}), errUsageNoCounts},
		{"usage named unavailable with counts", entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess, Usage: Usage{State: UsageUnavailable, Output: 1}}), errUsageNoCounts},
		{"cached over input", entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess, Usage: Usage{State: UsageMeasured, Input: 10, Cached: 11}}), errUsageSubset},
		{"reasoning over output", entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess, Usage: Usage{State: UsageMeasured, Output: 10, Reasoning: 11}}), errUsageSubset},
		{"estimate negative", entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess, Composition: Composition{Estimated: true, Images: -1}}), errCompNegative},
		{"estimate missing with counts", entry(chatRun, AttemptEnded{Attempt: goodRef, Outcome: OutcomeSuccess, Composition: Composition{ToolArguments: 4}}), errCompNoEstimate},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			err := Validate(test.entry)
			require.Error(t, err)
			assert.Equal(t, "signals: "+string(test.entry.Event.Name())+": "+test.want.Error(), err.Error())
		})
	}
}

func TestValidateChecksTheEnvelope(t *testing.T) {
	t.Parallel()

	assert.EqualError(t, Validate(Entry{Time: testTime}), "signals: nil event")
	assert.EqualError(t, Validate(Entry{Event: LaunchStarted{}}), "signals: app.launch.started: time is not set")
	local := time.FixedZone("somewhere", 3600)
	assert.EqualError(t, Validate(Entry{Time: testTime.In(local), Event: LaunchStarted{}}), "signals: app.launch.started: time is not UTC")
	assert.EqualError(t,
		Validate(Entry{Time: testTime, Correlation: Correlation{RunID: "not an id"}, Event: LaunchStarted{}}),
		"signals: app.launch.started: correlation has an unsafe identifier")
}

// A validation message describes the rule. It never repeats what was
// recorded, so it can be logged.
func TestValidationMessagesDoNotRepeatRecordedValues(t *testing.T) {
	t.Parallel()

	const secret = "FAKE-SECRET-sk-000"
	bad := []Entry{
		entry(chatRun, AttemptStarted{Attempt: AttemptRef{Call: secret + " ", Try: 1}}),
		entry(chatRun, AttemptStarted{Attempt: AttemptRef{Call: "c", Try: 1, Provider: ProviderFamily(secret)}}),
		entry(chatRun, RunEnded{Outcome: OutcomeFailed, Error: ErrorCode(secret)}),
		entry(Correlation{RunID: secret + "\n"}, LaunchStarted{}),
		entry(chatRun, AttemptEnded{Attempt: AttemptRef{Call: "c", Try: 1, Provider: ProviderOther, Slot: SlotOther, Billing: BillingUnknown, Model: secret + " x"}}),
	}
	for _, e := range bad {
		err := Validate(e)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "FAKE-SECRET")
	}
}

func TestNewEntryReadsTheContextAndUsesUTC(t *testing.T) {
	t.Parallel()

	ctx := WithCorrelation(t.Context(), chatRun)
	local := time.FixedZone("somewhere", -5*3600)
	got := NewEntry(ctx, testTime.In(local), RunStarted{})

	assert.Equal(t, Entry{Time: testTime, Correlation: chatRun, Event: RunStarted{}}, got)
	assert.Equal(t, time.UTC, got.Time.Location())
	require.NoError(t, Validate(got))

	var none context.Context
	assert.Equal(t, Correlation{}, NewEntry(none, testTime, LaunchStarted{}).Correlation)
}

// Pointer method sets and embedding can satisfy Event without supplying an
// immutable event value. Never invoke their methods during validation.
func TestValidateRequiresCatalogValues(t *testing.T) {
	t.Parallel()
	type extended struct {
		LaunchStarted
		Private string
	}
	for _, event := range []Event{extended{Private: "fixture-private"}, &LaunchStarted{}, (*LaunchStarted)(nil)} {
		assert.Error(t, Validate(entry(Correlation{}, event)))
	}
}

func TestToolClassAndDuration(t *testing.T) {
	t.Parallel()
	assert.NoError(t, Validate(entry(chatRun, ToolEnded{Class: ToolBrowser, Outcome: OutcomeSuccess})))
	assert.Error(t, Validate(entry(chatRun, ToolEnded{Class: "custom-sensitive-name", Outcome: OutcomeSuccess})))
	assert.Error(t, Validate(entry(chatRun, ToolEnded{Class: ToolFiles, Duration: -time.Second, Outcome: OutcomeSuccess})))
}

func TestBrowserContract(t *testing.T) {
	t.Parallel()
	e := BrowserEnded{Driver: BrowserChrome, Action: BrowserRead, Outcome: OutcomeSuccess, Partial: true}
	require.NoError(t, Validate(entry(chatRun, e)))
	e.Stale = true
	require.Error(t, Validate(entry(chatRun, e)))
	e.Driver = "profile"
	require.False(t, e.Driver.Valid())
	require.Error(t, Validate(entry(chatRun, e)))
	e.Driver = BrowserSafari
	e.Action = "origin"
	require.False(t, e.Action.Valid())
	require.Error(t, Validate(entry(chatRun, e)))
}
