package agent

import (
	"errors"
	"fmt"
)

var ErrMaxStepsExceeded = errors.New("agent exceeded max steps without final response")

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
