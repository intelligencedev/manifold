package signals

import (
	"context"
	"errors"
	"time"
)

// Name is the stable name of an event. It is also the value of the "event"
// field of a log record.
type Name string

const (
	NameBrowserEnded        Name = "browser.ended"
	NameToolEnded           Name = "tool.ended"
	NameWindowHidden        Name = "app.window.hidden"
	NameWindowShown         Name = "app.window.shown"
	NameLaunchForwarded     Name = "app.launch.forwarded"
	NameTrayUnavailable     Name = "app.tray.unavailable"
	NameShutdownStarted     Name = "app.shutdown.started"
	NameSleepStarted        Name = "app.sleep.started"
	NameWakeObserved        Name = "app.wake.observed"
	NameLaunchStarted       Name = "app.launch.started"
	NameLaunchPhaseEnded    Name = "app.launch.phase.ended"
	NameLaunchEnded         Name = "app.launch.ended"
	NameSetupStepEnded      Name = "setup.step.ended"
	NameRunStarted          Name = "run.started"
	NameRunStateChanged     Name = "run.state.changed"
	NameRunFirstVisible     Name = "run.first_visible"
	NameRunEnded            Name = "run.ended"
	NameRunInterrupted      Name = "run.interrupted"
	NameAttemptStarted      Name = "provider.attempt.started"
	NameAttemptFirstContent Name = "provider.attempt.first_content"
	NameAttemptEnded        Name = "provider.attempt.ended"
)

// Event is one typed observation. Only this package defines events.
type Event interface {
	// Name returns the stable name of the event.
	Name() Name
	// check reports the first rule the event breaks, given where it was
	// recorded. It also keeps the set of events closed.
	check(c Correlation) error
}

// Entry is an event as a recorder received it: what happened, when, and
// where it belongs.
type Entry struct {
	// Time is the wall time of the lifecycle point, in UTC.
	Time        time.Time
	Correlation Correlation
	Event       Event
}

// NewEntry builds the entry for an event recorded now with ctx. Recorders
// call it inside Record, before they return.
func NewEntry(ctx context.Context, now time.Time, e Event) Entry {
	return Entry{Time: now.UTC(), Correlation: CorrelationFrom(ctx), Event: e}
}

// WindowHidden is emitted after hiding the window with microphone capture stopped.
type WindowHidden struct{}

func (WindowHidden) Name() Name { return NameWindowHidden }

// WindowShown records the initial show or explicit foreground activation.
type WindowShown struct{}

func (WindowShown) Name() Name { return NameWindowShown }

// LaunchForwarded records the second launch received by the running host.
type LaunchForwarded struct{}

func (LaunchForwarded) Name() Name { return NameLaunchForwarded }

// TrayUnavailable records the first notification of tray failure.
type TrayUnavailable struct{}

func (TrayUnavailable) Name() Name { return NameTrayUnavailable }

// ShutdownStarted marks the start of host teardown, before the backend drains.
type ShutdownStarted struct{}

func (ShutdownStarted) Name() Name { return NameShutdownStarted }

// SleepStarted marks a native system suspend notification.
type SleepStarted struct{}

// WakeObserved marks a native system resume notification. Duration is the
// observed wall interval since suspension, or zero when it is unknown.
type WakeObserved struct{ Duration time.Duration }

func (SleepStarted) Name() Name { return NameSleepStarted }
func (WakeObserved) Name() Name { return NameWakeObserved }

// LaunchStarted is recorded once, as early in the process as a recorder
// exists. A launch with no LaunchEnded was interrupted.
type LaunchStarted struct{}

// LaunchPhaseEnded is recorded when one launch phase succeeds or fails.
type LaunchPhaseEnded struct {
	Phase LaunchPhase
	// Duration is the time spent in this phase alone.
	Duration time.Duration
	Outcome  Outcome
	Error    ErrorCode
}

// LaunchEnded is recorded once: when the first interactive frame is shown, or
// when the launch fails.
type LaunchEnded struct {
	// Duration is measured from process start.
	Duration time.Duration
	Outcome  Outcome
	Error    ErrorCode
}

// SetupStepEnded is recorded each time a setup step is tried and ends. A
// repeated try is a new event.
type SetupStepEnded struct {
	Step      SetupStep
	Duration  time.Duration
	Outcome   Outcome
	Error     ErrorCode
	Retryable bool
}

// RunStarted is recorded once, when a root operation is accepted. The
// context carries its RunID and Operation. Child agents, retries, reconnects
// and resumed checkpoints never record another one.
type RunStarted struct{}

// RunStateChanged is recorded when a run that has not ended starts waiting or
// starts executing. It feeds the active and waiting gauges.
type RunStateChanged struct {
	State RunState
}

// RunFirstVisible is the time from submit in the WebView to the first
// nonempty assistant text rendered in that same WebView. Both ends are read
// from the WebView clock; it is never combined with a Go duration. It is
// recorded at most once per run.
type RunFirstVisible struct {
	Duration time.Duration
	Mode     ResponseMode
}

// RunEnded is recorded once, at the terminal transition of a run. Runs are
// counted by this time.
type RunEnded struct {
	Outcome Outcome
	Error   ErrorCode
	Mode    ResponseMode
	// Wall is the end-to-end time from acceptance to the terminal transition,
	// waits included.
	Wall time.Duration
	// Active is the time a worker spent executing. Overlapping child work is
	// counted once.
	Active time.Duration
	// QueueWait is the time spent accepted and not yet executing.
	QueueWait time.Duration
	// HumanWait is the time spent waiting for an approval or other input.
	HumanWait time.Duration
	// Resumed is true when the run continued after the process stopped or the
	// machine slept. Its durations then span more than one monotonic clock;
	// they are kept out of latency distributions.
	Resumed bool
	// Interrupted is the part of Wall during which the run could not make
	// progress because the process was stopped or asleep.
	Interrupted time.Duration
}

// RunInterrupted is recorded when a worker stops executing a run that has not
// ended: its claim expired, its process is gone, or the computer is going to
// sleep. The run stays active and is claimed again later.
type RunInterrupted struct {
	Reason InterruptReason
}

// AttemptDetail describes the shape of one provider request and its response
// in sizes and fixed categories. It never holds generated text, reasoning,
// prompts or tool arguments. The zero value means the producer had no detail.
type AttemptDetail struct {
	// Step is the 1-based model step of the run, or zero when unknown.
	Step int
	// StepTry is the 1-based request for that step, counted across task
	// attempts and restarts, or zero when unknown.
	StepTry int
	// VisibleChars is the length of the answer text received.
	VisibleChars int64
	// PendingToolCalls is the number of tool calls left unfinished.
	PendingToolCalls int64
	// ToolArgumentBytes is the size of all tool arguments received.
	ToolArgumentBytes int64
	Terminal          TerminalEvent
	Stop              StopReason
	// Limit is set when the response stopped at the output limit.
	Limit    OutputLimitKind
	Recovery RecoveryStrategy
	// Idle is the time between the last provider event and the end.
	Idle time.Duration
}

// AttemptRef identifies one provider request. Call is an opaque identifier
// made once per model call with [NewID]; Try is the 1-based try of that call.
// Usage is counted once per (Call, Try). A replay of a stored result either
// reuses the pair or records nothing.
type AttemptRef struct {
	Call     string
	Try      int
	Provider ProviderFamily
	Slot     ModelSlot
	Billing  Billing
	// DirectAPI identifies an exact model sent to the provider's own API. It
	// conveys no billing assumption. Never persist URLs or credential fields.
	DirectAPI bool
	// Model is the configured model name after [CleanModel]. It is a record
	// field for grouping in local queries, with a top set and "other". It is
	// not a metric label.
	Model string
	// Streamed is true when the request asks for a streamed response.
	Streamed bool
}

// AttemptStarted is recorded when a provider request is sent.
type AttemptStarted struct {
	Attempt AttemptRef
}

// AttemptFirstContent is the time from sending a provider request to its
// first content delta, on the Go clock. It is recorded at most once per
// attempt, and only for streamed attempts that produce content.
type AttemptFirstContent struct {
	Attempt  AttemptRef
	Duration time.Duration
}

// AttemptEnded is recorded once per provider request, on every return path.
// A failed try that is followed by another try is still one ended attempt,
// and its usage is still counted if the provider reported any.
type AttemptEnded struct {
	Attempt   AttemptRef
	Outcome   Outcome
	Error     ErrorCode
	Retryable bool
	// Duration is the time from sending the request to its last byte or its
	// failure.
	Duration    time.Duration
	Usage       Usage
	Composition Composition
	Detail      AttemptDetail
}

func (LaunchStarted) Name() Name       { return NameLaunchStarted }
func (LaunchPhaseEnded) Name() Name    { return NameLaunchPhaseEnded }
func (LaunchEnded) Name() Name         { return NameLaunchEnded }
func (SetupStepEnded) Name() Name      { return NameSetupStepEnded }
func (RunStarted) Name() Name          { return NameRunStarted }
func (RunStateChanged) Name() Name     { return NameRunStateChanged }
func (RunFirstVisible) Name() Name     { return NameRunFirstVisible }
func (RunEnded) Name() Name            { return NameRunEnded }
func (RunInterrupted) Name() Name      { return NameRunInterrupted }
func (AttemptStarted) Name() Name      { return NameAttemptStarted }
func (AttemptFirstContent) Name() Name { return NameAttemptFirstContent }
func (AttemptEnded) Name() Name        { return NameAttemptEnded }

// ToolEnded measures one actual dispatch. A checkpoint replay, policy
// refusal or composite wrapper does not invoke the underlying tool.
type ToolEnded struct {
	Class    ToolClass
	Duration time.Duration
	Outcome  Outcome
	Error    ErrorCode
}

func (ToolEnded) Name() Name { return NameToolEnded }

// BrowserEnded describes one driver action or lifecycle decision. A partial
// read is still a successful action. Never attach the page, site or user input.
type BrowserEnded struct {
	Driver   BrowserDriver
	Action   BrowserAction
	Outcome  Outcome
	Duration time.Duration
	Partial  bool
	Stale    bool
}

func (BrowserEnded) Name() Name { return NameBrowserEnded }

func (e BrowserEnded) check(Correlation) error {
	if !e.Driver.Valid() || !e.Action.Valid() {
		return errors.New("invalid browser category")
	}
	if e.Partial && e.Outcome != OutcomeSuccess || e.Stale && e.Outcome == OutcomeSuccess {
		return errors.New("invalid browser result")
	}
	return checkEnd(e.Outcome, "", false, e.Duration)
}
