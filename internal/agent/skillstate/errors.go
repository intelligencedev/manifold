package skillstate

import (
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrNilProvider reports a step attempted without a model provider.
	ErrNilProvider = errors.New("skillstate provider is nil")
	// ErrNoStep reports a model response that carried no decodable step.
	ErrNoStep = errors.New("skillstate response contained no step")
	// ErrRetriesExhausted reports a patch that stayed invalid across retries.
	ErrRetriesExhausted = errors.New("skillstate patch retries exhausted")
)

// RetryExhaustedError reports the diagnostics from the final rejected attempt.
// The state is unchanged when this is returned.
type RetryExhaustedError struct {
	Attempts    int
	Diagnostics []Diagnostic
}

func (e RetryExhaustedError) Error() string {
	if len(e.Diagnostics) == 0 {
		return fmt.Sprintf("%s after %d attempt(s)", ErrRetriesExhausted, e.Attempts)
	}
	reasons := make([]string, 0, len(e.Diagnostics))
	for _, diag := range e.Diagnostics {
		if diag.Severity == SeverityError {
			reasons = append(reasons, diag.String())
		}
	}
	return fmt.Sprintf("%s after %d attempt(s): %s", ErrRetriesExhausted, e.Attempts, strings.Join(reasons, "; "))
}

func (e RetryExhaustedError) Unwrap() error { return ErrRetriesExhausted }
