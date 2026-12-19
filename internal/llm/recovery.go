package llm

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// OutputLimitKind names what a generation spent its output allowance on.
type OutputLimitKind string

const (
	// OutputLimitReasoning means reasoning used the allowance before any
	// answer or tool call was produced.
	OutputLimitReasoning OutputLimitKind = "reasoning"
	// OutputLimitToolArguments means the arguments of a tool call were cut off.
	OutputLimitToolArguments OutputLimitKind = "tool_arguments"
	// OutputLimitText means visible answer text was cut off.
	OutputLimitText OutputLimitKind = "text"
	// OutputLimitUnknown means the provider reported the limit without
	// enough detail to tell the cases apart.
	OutputLimitUnknown OutputLimitKind = "unknown"
)

// RecoveryStrategy names how a request was changed after an earlier attempt
// at the same step ran out of output.
type RecoveryStrategy string

const (
	RecoveryNone RecoveryStrategy = ""
	// RecoveryConcise asks for a shorter step.
	RecoveryConcise RecoveryStrategy = "concise"
	// RecoveryReduceReasoning lowers the reasoning effort by one level.
	RecoveryReduceReasoning RecoveryStrategy = "reduce_reasoning"
	// RecoverySplitToolCalls asks for smaller, complete tool calls.
	RecoverySplitToolCalls RecoveryStrategy = "split_tool_calls"
	// RecoveryContinueText resumes an answer after its last delivered text.
	RecoveryContinueText RecoveryStrategy = "continue_text"
	// RecoveryMinimalStep uses the lowest reasoning effort and a strict size
	// limit for the step.
	RecoveryMinimalStep RecoveryStrategy = "minimal_step"
	// RecoveryAcceptCompleted keeps the complete tool calls of a truncated
	// response and drops the unfinished remainder.
	RecoveryAcceptCompleted RecoveryStrategy = "accept_completed"
)

// MaxOutputRecoveryLevel is the last level at which a provider changes a
// request. A step that fails there has no further automatic strategy.
const MaxOutputRecoveryLevel = 2

// OutputLimitError reports a generation that the provider stopped at its
// output-token limit. It carries sizes only, never generated content.
type OutputLimitError struct {
	Kind             OutputLimitKind
	ResponseID       string
	OutputTokens     int
	ReasoningTokens  int
	ReasoningKnown   bool
	TextChars        int
	ToolArgBytes     int
	PendingToolCalls int
	// ProviderLimit is true when the request set no limit of its own, so
	// the cap came from the provider, the model or a proxy in between.
	ProviderLimit bool
}

func (e *OutputLimitError) Error() string {
	return fmt.Sprintf("responses stream incomplete (%s): max_output_tokens", e.ResponseID)
}

// AsOutputLimit returns the output-limit failure in err's chain.
func AsOutputLimit(err error) (*OutputLimitError, bool) {
	var limit *OutputLimitError
	ok := errors.As(err, &limit)
	return limit, ok
}

// InferencePhase is what a provider request is doing right now.
type InferencePhase string

const (
	PhaseWaitingProvider   InferencePhase = "waiting_provider"
	PhaseReasoning         InferencePhase = "reasoning"
	PhaseGeneratingText    InferencePhase = "generating_text"
	PhaseGeneratingToolArg InferencePhase = "generating_tool_arguments"
	PhaseRecoveringOutput  InferencePhase = "recovering_output_limit"
	PhaseRetrying          InferencePhase = "retrying"
)

// AttemptReport describes one finished provider request without its content.
type AttemptReport struct {
	Try              int
	Strategy         RecoveryStrategy
	Level            int
	Duration         time.Duration
	InputTokens      int
	OutputTokens     int
	ReasoningTokens  int
	ReasoningKnown   bool
	TextChars        int
	ToolArgBytes     int
	PendingToolCalls int
	TerminalEvent    string
	StopReason       string
	SinceLastEvent   time.Duration
	// OutputLimit is set when the attempt ended at the output limit.
	OutputLimit *OutputLimitError
	// Err is the attempt's failure, nil on success.
	Err error
	// WillRetry is true when the provider sends another request for the
	// same step after this one.
	WillRetry bool
	// NextStrategy is the strategy of that next request.
	NextStrategy RecoveryStrategy
}

// InferenceRecovery connects one model step to the caller that owns its retry
// budget. The provider reads the starting level and reports every request.
type InferenceRecovery struct {
	// Level is the number of earlier output-limit failures at this step,
	// including those of earlier task attempts.
	Level int
	// LastKind is the kind of the most recent such failure.
	LastKind OutputLimitKind
	// Step is the 0-based model step of the run.
	Step int
	// StepTry is the 1-based number of the next request at this step,
	// counted across task attempts. Zero means the caller does not count.
	StepTry int
	// Attempts is the number of provider requests the caller still allows
	// at this step. Zero means the provider's own default.
	Attempts int
	// OnPhase receives phase changes. It must not block.
	OnPhase func(InferencePhase)
	// OnAttempt receives each finished request. It must not block for long.
	OnAttempt func(AttemptReport)
}

type inferenceRecoveryKey struct{}

// WithInferenceRecovery attaches r to the requests made with ctx.
func WithInferenceRecovery(ctx context.Context, r *InferenceRecovery) context.Context {
	return context.WithValue(ctx, inferenceRecoveryKey{}, r)
}

// InferenceRecoveryFrom returns the recovery attached to ctx, or nil.
func InferenceRecoveryFrom(ctx context.Context) *InferenceRecovery {
	r, _ := ctx.Value(inferenceRecoveryKey{}).(*InferenceRecovery)
	return r
}

// Phase reports a phase change. It is safe on a nil receiver.
func (r *InferenceRecovery) Phase(p InferencePhase) {
	if r != nil && r.OnPhase != nil {
		r.OnPhase(p)
	}
}

// Report records a finished request. It is safe on a nil receiver.
func (r *InferenceRecovery) Report(report AttemptReport) {
	if r != nil && r.OnAttempt != nil {
		r.OnAttempt(report)
	}
}

// PlanOutputRecovery chooses how the next request differs after failures
// earlier output-limit failures, the last of which was kind. It returns false
// when no automatic strategy is left.
func PlanOutputRecovery(kind OutputLimitKind, failures int) (RecoveryStrategy, bool) {
	switch {
	case failures <= 0:
		return RecoveryNone, true
	case failures > MaxOutputRecoveryLevel:
		return RecoveryNone, false
	case kind == OutputLimitText:
		return RecoveryContinueText, true
	case failures == MaxOutputRecoveryLevel:
		return RecoveryMinimalStep, true
	case kind == OutputLimitReasoning:
		return RecoveryReduceReasoning, true
	case kind == OutputLimitToolArguments:
		return RecoverySplitToolCalls, true
	default:
		return RecoveryConcise, true
	}
}
