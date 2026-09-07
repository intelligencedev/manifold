package agent

import (
	"errors"
	"fmt"
)

var ErrMaxStepsExceeded = errors.New("agent exceeded max steps without final response")

// ErrSkillStateNoAction reports a state-mode step that neither finished nor
// selected an action, which would otherwise spin without progress.
var ErrSkillStateNoAction = errors.New("skill state step selected no action and did not finish")

// SkillStateNoActionError identifies the step that stalled.
type SkillStateNoActionError struct {
	Step int
}

func (e SkillStateNoActionError) Error() string {
	return fmt.Sprintf("%s (step %d)", ErrSkillStateNoAction, e.Step)
}

func (e SkillStateNoActionError) Unwrap() error {
	return ErrSkillStateNoAction
}

type MaxStepsExceededError struct {
	MaxSteps int
}

func (e MaxStepsExceededError) Error() string {
	if e.MaxSteps > 0 {
		return fmt.Sprintf("agent exceeded max steps (%d) without final response", e.MaxSteps)
	}
	return ErrMaxStepsExceeded.Error()
}

func (e MaxStepsExceededError) Unwrap() error {
	return ErrMaxStepsExceeded
}

// ErrRepeatedToolErrors marks a run aborted because one tool returned errors
// repeatedly, preventing an unbounded retry loop.
var ErrRepeatedToolErrors = errors.New("agent aborted after repeated tool failures")

// RepeatedToolErrorError reports the tool whose consecutive failures tripped the
// loop guard.
type RepeatedToolErrorError struct {
	Tool      string
	Count     int
	LastError string
}

func (e RepeatedToolErrorError) Error() string {
	return fmt.Sprintf("tool %q failed %d times in a row: %s", e.Tool, e.Count, e.LastError)
}

func (e RepeatedToolErrorError) Unwrap() error {
	return ErrRepeatedToolErrors
}
