package signals

import (
	"errors"
	"fmt"
	"time"
)

// Validate reports the first contract rule an entry breaks, or nil. The
// message names the event and the rule and contains no recorded value, so it
// is safe to log. A recorder drops and counts an entry that fails; a test
// recorder fails the test.
func Validate(e Entry) error {
	if e.Event == nil {
		return errors.New("signals: nil event")
	}
	// Pointers and types embedding an event also satisfy Event, but may be
	// nil, mutable or carry additional fields. Reject them before calling any
	// methods, including Name on an error path.
	switch e.Event.(type) {
	case WindowHidden, WindowShown, LaunchForwarded, TrayUnavailable, ShutdownStarted,
		SleepStarted, WakeObserved, LaunchStarted, LaunchPhaseEnded, LaunchEnded, SetupStepEnded,
		RunStarted, RunStateChanged, RunFirstVisible, RunEnded, RunInterrupted,
		AttemptStarted, AttemptFirstContent, AttemptEnded, ToolEnded, BrowserEnded:
	default:
		return errors.New("signals: expected a catalog event value")
	}
	if e.Time.IsZero() {
		return invalid(e.Event, "time is not set")
	}
	if e.Time.Location() != time.UTC {
		return invalid(e.Event, "time is not UTC")
	}
	if e.Correlation != e.Correlation.clean() {
		return invalid(e.Event, "correlation has an unsafe identifier")
	}
	if err := e.Event.check(e.Correlation); err != nil {
		return invalid(e.Event, err.Error())
	}
	return nil
}

func invalid(e Event, rule string) error {
	return fmt.Errorf("signals: %s: %s", e.Name(), rule)
}

var (
	errNoRun          = errors.New("context has no run id or run operation")
	errDuration       = errors.New("duration is negative")
	errOutcome        = errors.New("outcome is not set or unknown")
	errErrorCode      = errors.New("error code is unknown")
	errSuccessError   = errors.New("success carries an error code or retryable")
	errPhase          = errors.New("launch phase is unknown")
	errStep           = errors.New("setup step is unknown")
	errState          = errors.New("run state is unknown")
	errMode           = errors.New("response mode is not set or unknown")
	errToolOnlyText   = errors.New("a tool-only run has no visible text")
	errPartOverWall   = errors.New("a part of the run is longer than its wall time")
	errInterrupted    = errors.New("interrupted time without resumed")
	errCall           = errors.New("attempt has no valid call id")
	errTry            = errors.New("attempt try is not 1 or more")
	errProvider       = errors.New("provider family is unknown")
	errSlot           = errors.New("model slot is unknown")
	errBilling        = errors.New("billing mode is unknown")
	errModel          = errors.New("model name was not cleaned")
	errNotStreamed    = errors.New("first content on an attempt that is not streamed")
	errUsageState     = errors.New("usage state is unknown")
	errUsageNegative  = errors.New("usage count is negative")
	errUsageNoCounts  = errors.New("unavailable usage carries counts")
	errUsageSubset    = errors.New("cached or reasoning tokens exceed their total")
	errCompNegative   = errors.New("request estimate is negative")
	errCompNoEstimate = errors.New("missing request estimate carries counts")
)

func (WindowHidden) check(Correlation) error    { return nil }
func (WindowShown) check(Correlation) error     { return nil }
func (LaunchForwarded) check(Correlation) error { return nil }
func (TrayUnavailable) check(Correlation) error { return nil }
func (ShutdownStarted) check(Correlation) error { return nil }
func (SleepStarted) check(Correlation) error    { return nil }
func (e WakeObserved) check(Correlation) error {
	if e.Duration < 0 {
		return errDuration
	}
	return nil
}
func (LaunchStarted) check(Correlation) error { return nil }

func (e LaunchPhaseEnded) check(Correlation) error {
	if !e.Phase.Valid() {
		return errPhase
	}
	return checkEnd(e.Outcome, e.Error, false, e.Duration)
}

func (e LaunchEnded) check(Correlation) error {
	return checkEnd(e.Outcome, e.Error, false, e.Duration)
}

func (e SetupStepEnded) check(Correlation) error {
	if !e.Step.Valid() {
		return errStep
	}
	return checkEnd(e.Outcome, e.Error, e.Retryable, e.Duration)
}

func (RunStarted) check(c Correlation) error { return checkRun(c) }

func (e RunStateChanged) check(c Correlation) error {
	if !e.State.Valid() {
		return errState
	}
	return checkRun(c)
}

func (e RunInterrupted) check(c Correlation) error {
	if !e.Reason.Valid() {
		return errors.New("interrupt reason is unknown")
	}
	return checkRun(c)
}

func (d AttemptDetail) check() error {
	switch {
	case d.Step < 0 || d.StepTry < 0 || d.VisibleChars < 0 || d.PendingToolCalls < 0 || d.ToolArgumentBytes < 0 || d.Idle < 0:
		return errors.New("attempt detail is negative")
	case d.Terminal != "" && !d.Terminal.Valid():
		return errors.New("terminal event is unknown")
	case d.Stop != "" && !d.Stop.Valid():
		return errors.New("stop reason is unknown")
	case d.Limit != "" && !d.Limit.Valid():
		return errors.New("output limit kind is unknown")
	case d.Recovery != "" && !d.Recovery.Valid():
		return errors.New("recovery strategy is unknown")
	}
	return nil
}

func (e RunFirstVisible) check(c Correlation) error {
	switch {
	case e.Duration < 0:
		return errDuration
	case !e.Mode.Valid():
		return errMode
	case e.Mode == ModeToolOnly:
		return errToolOnlyText
	}
	return checkRun(c)
}

func (e RunEnded) check(c Correlation) error {
	if err := checkRun(c); err != nil {
		return err
	}
	if err := checkEnd(e.Outcome, e.Error, false, e.Wall); err != nil {
		return err
	}
	// A run that ends before it answers has no mode. A successful one has.
	if e.Mode != "" || e.Outcome == OutcomeSuccess {
		if !e.Mode.Valid() {
			return errMode
		}
	}
	for _, part := range []time.Duration{e.Active, e.QueueWait, e.HumanWait, e.Interrupted} {
		if part < 0 {
			return errDuration
		}
		if part > e.Wall {
			return errPartOverWall
		}
	}
	if e.Interrupted > 0 && !e.Resumed {
		return errInterrupted
	}
	return nil
}

func (e AttemptStarted) check(Correlation) error { return e.Attempt.check() }

func (e AttemptFirstContent) check(Correlation) error {
	if e.Duration < 0 {
		return errDuration
	}
	if !e.Attempt.Streamed {
		return errNotStreamed
	}
	return e.Attempt.check()
}

func (e AttemptEnded) check(Correlation) error {
	if err := e.Attempt.check(); err != nil {
		return err
	}
	if err := checkEnd(e.Outcome, e.Error, e.Retryable, e.Duration); err != nil {
		return err
	}
	if err := e.Usage.check(); err != nil {
		return err
	}
	if err := e.Detail.check(); err != nil {
		return err
	}
	return e.Composition.check()
}

func (a AttemptRef) check() error {
	switch {
	case !ValidID(a.Call):
		return errCall
	case a.Try < 1 || a.Try > maxAttempt:
		return errTry
	case !a.Provider.Valid():
		return errProvider
	case !a.Slot.Valid():
		return errSlot
	case !a.Billing.Valid():
		return errBilling
	case a.Model != CleanModel(a.Model):
		return errModel
	}
	return nil
}

func (u Usage) check() error {
	if u.State != "" && !u.State.Valid() {
		return errUsageState
	}
	if u.Input < 0 || u.Output < 0 || u.Cached < 0 || u.Reasoning < 0 {
		return errUsageNegative
	}
	if u.Kind() == UsageUnavailable && u != (Usage{State: u.State}) {
		return errUsageNoCounts
	}
	if u.Cached > u.Input || u.Reasoning > u.Output {
		return errUsageSubset
	}
	return nil
}

func (c Composition) check() error {
	if c.Images < 0 || c.ToolSchemas < 0 || c.ToolArguments < 0 ||
		c.FreshToolResults < 0 || c.ReplayedToolResults < 0 || c.SavedToolResults < 0 {
		return errCompNegative
	}
	if !c.Estimated && c != (Composition{}) {
		return errCompNoEstimate
	}
	return nil
}

func checkRun(c Correlation) error {
	if c.RunID == "" || !c.Operation.IsRun() {
		return errNoRun
	}
	return nil
}

func checkEnd(outcome Outcome, code ErrorCode, retryable bool, d time.Duration) error {
	switch {
	case d < 0:
		return errDuration
	case !outcome.Valid():
		return errOutcome
	case code != "" && !code.Valid():
		return errErrorCode
	case outcome == OutcomeSuccess && (code != "" || retryable):
		return errSuccessError
	}
	return nil
}

func (e ToolEnded) check(Correlation) error {
	if !e.Class.Valid() {
		return errors.New("unknown tool class")
	}
	return checkEnd(e.Outcome, e.Error, false, e.Duration)
}
