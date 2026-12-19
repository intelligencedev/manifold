package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"manifold/internal/llm"
	"manifold/internal/observability"
)

const (
	// recoveryEpochCheckpointKey holds the number of times the user resumed
	// the run. Each resume grants a fresh, smaller budget.
	recoveryEpochCheckpointKey = "recovery:epoch"
	// maxInterruptedTries bounds how often one model step may start and be
	// cut off (lost lease, crash, sleep without notice) before the run stops
	// and asks the user.
	maxInterruptedTries = 4
	maxLedgerTries      = 16
)

// Try outcomes kept in the ledger.
const (
	tryStarted     = "started"
	trySuccess     = "success"
	tryOutputLimit = "output_limit"
	tryError       = "error"
	tryCancelled   = "cancelled"
	tryInterrupted = "interrupted"
)

// Reasons a step ran out of automatic recovery.
const (
	ExhaustedOutputLimit = "output_limit"
	ExhaustedInterrupted = "interrupted"
)

// CheckpointReplacer is implemented by a RunCheckpointer that can overwrite a
// value. The recovery ledger needs it to survive worker and process restarts;
// without it the ledger lasts for one engine run.
type CheckpointReplacer interface {
	Replace(ctx context.Context, key string, value any) error
}

// InferenceStatus is a change in what the current model step is doing. It
// carries no generated content.
type InferenceStatus struct {
	Step int `json:"step"`
	// Phase is an llm.InferencePhase, or one of "executing_tool", "resumed"
	// and "recovery_exhausted".
	Phase string `json:"phase"`
	// Try is the 1-based request for this step, counted across restarts.
	Try      int    `json:"try,omitempty"`
	MaxTries int    `json:"max_tries,omitempty"`
	Strategy string `json:"strategy,omitempty"`
	// Kind says what the last output-limit failure ran out on.
	Kind   string `json:"kind,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Interrupted is the number of earlier tries of this step that were
	// cut off before they finished.
	Interrupted int `json:"interrupted,omitempty"`
}

// RecoveryExhaustedError stops a run whose model step used up its automatic
// recovery. Completed steps stay checkpointed; a resume grants a new budget.
type RecoveryExhaustedError struct {
	Step         int
	Reason       string
	Kind         llm.OutputLimitKind
	Tries        int
	OutputTokens int
	// ProviderLimit is true when the cap was not set by the request.
	ProviderLimit bool
	Cause         error
}

func (e *RecoveryExhaustedError) Error() string {
	if e.Reason == ExhaustedInterrupted {
		return fmt.Sprintf("This step was interrupted %d times before the model finished, so automatic retries stopped. Completed work is saved. Resume to continue from the last completed step.", e.Tries)
	}
	spent := "its output"
	switch e.Kind {
	case llm.OutputLimitReasoning:
		spent = "reasoning"
	case llm.OutputLimitToolArguments:
		spent = "one oversized tool call"
	case llm.OutputLimitText:
		spent = "a long answer"
	}
	limit := "the configured output limit"
	if e.ProviderLimit {
		limit = "the provider's output limit"
	}
	return fmt.Sprintf("The model reached %s %d times at this step, last on %s, and automatic recovery is exhausted. Completed work is saved. Resume to try once more, or retry with a different model or a lower reasoning effort.", limit, e.Tries, spent)
}

func (e *RecoveryExhaustedError) Unwrap() error { return e.Cause }

type inferenceTry struct {
	Epoch      int       `json:"epoch"`
	StartedAt  time.Time `json:"started_at"`
	Outcome    string    `json:"outcome"`
	Strategy   string    `json:"strategy,omitempty"`
	Kind       string    `json:"kind,omitempty"`
	StopReason string    `json:"stop_reason,omitempty"`
	DurationMs int64     `json:"duration_ms,omitempty"`
	Input      int       `json:"input_tokens,omitempty"`
	Output     int       `json:"output_tokens,omitempty"`
	Reasoning  int       `json:"reasoning_tokens,omitempty"`
	TextChars  int       `json:"text_chars,omitempty"`
	ArgBytes   int       `json:"tool_argument_bytes,omitempty"`
	Pending    int       `json:"pending_tool_calls,omitempty"`
}

// stepLedger is the recovery state of one model step. It is stored with the
// task, so a reclaimed or restarted run continues the count instead of
// starting over.
type stepLedger struct {
	Step           int            `json:"step"`
	LastCheckpoint string         `json:"last_checkpoint,omitempty"`
	TotalTries     int            `json:"total_tries"`
	LimitFailures  int            `json:"output_limit_failures"`
	LastKind       string         `json:"last_kind,omitempty"`
	ProviderLimit  bool           `json:"provider_limit,omitempty"`
	ElapsedMs      int64          `json:"elapsed_ms"`
	InputTokens    int64          `json:"input_tokens"`
	OutputTokens   int64          `json:"output_tokens"`
	Strategies     []string       `json:"strategies,omitempty"`
	Tries          []inferenceTry `json:"tries"`
}

func recoveryCheckpointKey(step int) string { return fmt.Sprintf("recovery:assistant:%d", step) }

func (l *stepLedger) count(epoch int, outcome string) int {
	n := 0
	for _, try := range l.Tries {
		if try.Epoch == epoch && try.Outcome == outcome {
			n++
		}
	}
	return n
}

// limitBudget returns how many output-limit failures this epoch may still
// have. The first epoch walks every strategy once. A later one starts at the
// level already reached, so it never repeats a request that failed before.
func (l *stepLedger) limitBudget(epoch int) int {
	inEpoch := l.count(epoch, tryOutputLimit)
	before := min(l.LimitFailures-inEpoch, llm.MaxOutputRecoveryLevel)
	return llm.MaxOutputRecoveryLevel + 1 - before - inEpoch
}

func (l *stepLedger) start(epoch int, strategy llm.RecoveryStrategy) *inferenceTry {
	if len(l.Tries) >= maxLedgerTries {
		l.Tries = append(l.Tries[:0], l.Tries[len(l.Tries)-maxLedgerTries+1:]...)
	}
	l.TotalTries++
	l.Tries = append(l.Tries, inferenceTry{Epoch: epoch, StartedAt: time.Now().UTC(), Outcome: tryStarted, Strategy: string(strategy)})
	if strategy != llm.RecoveryNone {
		l.Strategies = appendUnique(l.Strategies, string(strategy))
	}
	return &l.Tries[len(l.Tries)-1]
}

func appendUnique(list []string, value string) []string {
	for _, have := range list {
		if have == value {
			return list
		}
	}
	return append(list, value)
}

func (l *stepLedger) finish(try *inferenceTry, report llm.AttemptReport, cancelled bool) {
	switch {
	case report.OutputLimit != nil && report.Err != nil:
		try.Outcome = tryOutputLimit
		try.Kind = string(report.OutputLimit.Kind)
		l.LimitFailures++
		l.LastKind = try.Kind
		l.ProviderLimit = report.OutputLimit.ProviderLimit
	case report.Err == nil:
		try.Outcome = trySuccess
	case cancelled:
		try.Outcome = tryCancelled
	default:
		try.Outcome = tryError
	}
	if report.Strategy != llm.RecoveryNone {
		try.Strategy = string(report.Strategy)
		l.Strategies = appendUnique(l.Strategies, try.Strategy)
	}
	try.StopReason = report.StopReason
	try.DurationMs = report.Duration.Milliseconds()
	try.Input, try.Output, try.Reasoning = report.InputTokens, report.OutputTokens, report.ReasoningTokens
	try.TextChars, try.ArgBytes, try.Pending = report.TextChars, report.ToolArgBytes, report.PendingToolCalls
	l.ElapsedMs += try.DurationMs
	l.InputTokens += int64(report.InputTokens)
	l.OutputTokens += int64(report.OutputTokens)
}

type recoveryEpoch struct {
	N int `json:"n"`
}

func (e *Engine) loadStepLedger(ctx context.Context, step int) *stepLedger {
	ledger := &stepLedger{Step: step}
	if _, ok := e.Checkpointer.(CheckpointReplacer); ok {
		if found, err := e.loadCheckpoint(ctx, recoveryCheckpointKey(step), ledger); err != nil || !found {
			ledger = &stepLedger{Step: step}
		}
	} else {
		// Steps of one run are sequential, so the map needs no lock.
		if have := e.ledgers[step]; have != nil {
			ledger = have
		} else {
			if e.ledgers == nil {
				e.ledgers = map[int]*stepLedger{}
			}
			e.ledgers[step] = ledger
		}
	}
	ledger.Step = step
	if step > 0 {
		ledger.LastCheckpoint = assistantCheckpointKey(step - 1)
	}
	return ledger
}

// saveStepLedger writes the ledger even when the step was just cancelled. A
// run that lost its claim is refused by the store, which leaves the try
// recorded as started: the next attempt counts it as interrupted.
func (e *Engine) saveStepLedger(ctx context.Context, ledger *stepLedger) {
	replacer, ok := e.Checkpointer.(CheckpointReplacer)
	if !ok {
		return
	}
	if err := replacer.Replace(context.WithoutCancel(ctx), recoveryCheckpointKey(ledger.Step), ledger); err != nil {
		observability.LoggerWithTrace(ctx).Warn().Err(err).Int("step", ledger.Step).Msg("engine_recovery_ledger_save_failed")
	}
}

func (e *Engine) recoveryEpoch(ctx context.Context) int {
	var epoch recoveryEpoch
	if found, err := e.loadCheckpoint(ctx, recoveryEpochCheckpointKey, &epoch); err != nil || !found {
		return 0
	}
	return epoch.N
}

func (e *Engine) emitInferenceStatus(status InferenceStatus) {
	if e.OnInferenceStatus != nil {
		e.OnInferenceStatus(status)
	}
}

// withInferenceRecovery runs one model step under a retry budget that is
// stored with the run. It refuses to start a step whose budget is spent,
// tells the provider which recovery level earlier attempts reached, and
// records every request the provider makes.
func (e *Engine) withInferenceRecovery(ctx context.Context, step int, call func(context.Context) error) error {
	ledger := e.loadStepLedger(ctx, step)
	epoch := e.recoveryEpoch(ctx)
	// A try still marked started belongs to an attempt that never returned.
	for i := range ledger.Tries {
		if ledger.Tries[i].Outcome == tryStarted {
			ledger.Tries[i].Outcome = tryInterrupted
		}
	}
	interrupted := ledger.count(epoch, tryInterrupted)
	budget := ledger.limitBudget(epoch)
	kind := llm.OutputLimitKind(ledger.LastKind)
	maxTries := ledger.TotalTries + max(budget, 0)
	if interrupted >= maxInterruptedTries || budget <= 0 {
		exhausted := &RecoveryExhaustedError{Step: step, Reason: ExhaustedOutputLimit, Kind: kind, Tries: ledger.LimitFailures, OutputTokens: int(ledger.OutputTokens), ProviderLimit: ledger.ProviderLimit}
		if budget > 0 {
			exhausted.Reason, exhausted.Tries = ExhaustedInterrupted, interrupted
		}
		e.saveStepLedger(ctx, ledger)
		e.emitInferenceStatus(InferenceStatus{Step: step, Phase: "recovery_exhausted", Try: ledger.TotalTries, MaxTries: ledger.TotalTries, Reason: exhausted.Reason, Kind: string(kind), Interrupted: interrupted})
		return exhausted
	}
	level := min(ledger.LimitFailures, llm.MaxOutputRecoveryLevel)
	strategy := llm.RecoveryNone
	if level > 0 {
		planKind := kind
		if planKind == llm.OutputLimitText {
			planKind = llm.OutputLimitUnknown
		}
		strategy, _ = llm.PlanOutputRecovery(planKind, level)
	}
	if interrupted > 0 {
		e.emitInferenceStatus(InferenceStatus{Step: step, Phase: "resumed", Try: ledger.TotalTries + 1, MaxTries: maxTries, Reason: ExhaustedInterrupted, Interrupted: interrupted})
	}
	current := ledger.start(epoch, strategy)
	e.saveStepLedger(ctx, ledger)

	var lastLimit *llm.OutputLimitError
	rec := &llm.InferenceRecovery{
		Level: level, LastKind: kind, Step: step, StepTry: ledger.TotalTries, Attempts: budget,
		OnPhase: func(phase llm.InferencePhase) {
			status := InferenceStatus{Step: step, Phase: string(phase), Try: ledger.TotalTries, MaxTries: maxTries, Interrupted: interrupted}
			if phase == llm.PhaseRecoveringOutput && current != nil {
				status.Strategy, status.Kind = current.Strategy, ledger.LastKind
			}
			e.emitInferenceStatus(status)
		},
		OnAttempt: func(report llm.AttemptReport) {
			if current == nil {
				current = ledger.start(epoch, report.Strategy)
			}
			ledger.finish(current, report, errors.Is(report.Err, context.Canceled))
			current = nil
			if report.OutputLimit != nil && report.Err != nil {
				lastLimit = report.OutputLimit
			}
			if report.WillRetry {
				current = ledger.start(epoch, report.NextStrategy)
			}
			e.saveStepLedger(ctx, ledger)
		},
	}
	err := call(llm.WithInferenceRecovery(ctx, rec))
	// A provider that reports nothing leaves the try open. Close it here.
	if current != nil {
		ledger.finish(current, llm.AttemptReport{Err: err, Duration: time.Since(current.StartedAt)}, ctx.Err() != nil)
		e.saveStepLedger(ctx, ledger)
	}
	if limit, ok := llm.AsOutputLimit(err); ok {
		lastLimit = limit
	}
	if err != nil && lastLimit != nil && ctx.Err() == nil && ledger.limitBudget(epoch) <= 0 {
		e.emitInferenceStatus(InferenceStatus{Step: step, Phase: "recovery_exhausted", Try: ledger.TotalTries, MaxTries: ledger.TotalTries, Reason: ExhaustedOutputLimit, Kind: string(lastLimit.Kind)})
		return &RecoveryExhaustedError{Step: step, Reason: ExhaustedOutputLimit, Kind: lastLimit.Kind, Tries: ledger.LimitFailures, OutputTokens: int(ledger.OutputTokens), ProviderLimit: lastLimit.ProviderLimit, Cause: err}
	}
	return err
}
