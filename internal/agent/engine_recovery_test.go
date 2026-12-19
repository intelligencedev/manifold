package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
	"manifold/internal/tools"
)

// replacingCheckpointer can overwrite, as the durable store can.
type replacingCheckpointer struct{ *mapRunCheckpointer }

func (c replacingCheckpointer) Replace(ctx context.Context, key string, value any) error {
	return c.Save(ctx, key, value)
}

// limitedProvider behaves like a provider client under an output cap: it
// sends up to three requests per call, escalating from the level the caller
// supplies, and reports each one.
type limitedProvider struct {
	failures   int
	kind       llm.OutputLimitKind
	requests   int
	levels     []int
	strategies []llm.RecoveryStrategy
	block      func(context.Context) error
}

func (p *limitedProvider) Chat(context.Context, []llm.Message, []llm.ToolSchema, string) (llm.Message, error) {
	return llm.Message{}, errors.New("unexpected non-stream call")
}

func (p *limitedProvider) ChatStream(ctx context.Context, _ []llm.Message, _ []llm.ToolSchema, _ string, h llm.StreamHandler) error {
	rec := llm.InferenceRecoveryFrom(ctx)
	if rec == nil {
		return errors.New("no recovery in context")
	}
	level := rec.Level
	strategy := llm.RecoveryNone
	if level > 0 {
		strategy, _ = llm.PlanOutputRecovery(rec.LastKind, level)
	}
	attempts := 3
	if rec.Attempts > 0 {
		attempts = min(attempts, rec.Attempts)
	}
	for try := 1; try <= attempts; try++ {
		p.requests++
		p.levels = append(p.levels, level)
		p.strategies = append(p.strategies, strategy)
		rec.Phase(llm.PhaseWaitingProvider)
		if p.block != nil {
			if err := p.block(ctx); err != nil {
				rec.Report(llm.AttemptReport{Try: try, Strategy: strategy, Err: err})
				return err
			}
		}
		if p.failures == 0 {
			rec.Report(llm.AttemptReport{Try: try, Strategy: strategy, InputTokens: 100, OutputTokens: 20})
			h.OnDelta("done")
			return nil
		}
		p.failures--
		limit := &llm.OutputLimitError{Kind: p.kind, OutputTokens: 16384, ProviderLimit: true}
		level++
		next, ok := llm.PlanOutputRecovery(p.kind, level)
		retry := ok && try < attempts
		rec.Report(llm.AttemptReport{Try: try, Strategy: strategy, InputTokens: 100, OutputTokens: 16384, OutputLimit: limit, Err: limit, WillRetry: retry, NextStrategy: next})
		if !retry {
			return limit
		}
		strategy = next
	}
	return errors.New("unreachable")
}

func recoveryEngine(provider llm.Provider, cp RunCheckpointer, statuses *[]InferenceStatus) *Engine {
	return &Engine{
		LLM: provider, Tools: tools.NewRegistry(), MaxSteps: 3, Checkpointer: cp,
		OnInferenceStatus: func(s InferenceStatus) { *statuses = append(*statuses, s) },
	}
}

func phases(statuses []InferenceStatus) []string {
	out := make([]string, len(statuses))
	for i, s := range statuses {
		out[i] = s.Phase
	}
	return out
}

func loadLedger(t *testing.T, cp RunCheckpointer) stepLedger {
	t.Helper()
	var ledger stepLedger
	found, err := cp.Load(t.Context(), recoveryCheckpointKey(0), &ledger)
	require.NoError(t, err)
	require.True(t, found)
	return ledger
}

// Repeated exhaustion walks every strategy once, then stops. The budget is
// stored with the run: a restarted worker sends nothing more, and each resume
// by the user buys one request at the strictest level.
func TestRecoveryBudgetSurvivesRestartsAndResumes(t *testing.T) {
	t.Parallel()
	cp := replacingCheckpointer{newMapRunCheckpointer()}
	provider := &limitedProvider{failures: 4, kind: llm.OutputLimitReasoning}
	var statuses []InferenceStatus

	_, err := recoveryEngine(provider, cp, &statuses).RunStream(t.Context(), "go", nil)
	var exhausted *RecoveryExhaustedError
	require.ErrorAs(t, err, &exhausted)
	assert.Equal(t, ExhaustedOutputLimit, exhausted.Reason)
	assert.Equal(t, llm.OutputLimitReasoning, exhausted.Kind)
	assert.True(t, exhausted.ProviderLimit)
	assert.Contains(t, err.Error(), "provider's output limit")
	assert.Equal(t, 3, provider.requests)
	assert.Equal(t, []llm.RecoveryStrategy{llm.RecoveryNone, llm.RecoveryReduceReasoning, llm.RecoveryMinimalStep}, provider.strategies, "each retry must differ from the request that failed")
	assert.Equal(t, "recovery_exhausted", statuses[len(statuses)-1].Phase)
	ledger := loadLedger(t, cp)
	assert.Equal(t, 3, ledger.LimitFailures)
	assert.EqualValues(t, 3*16384, ledger.OutputTokens)
	assert.Equal(t, []string{"reduce_reasoning", "minimal_step"}, ledger.Strategies)

	// A reclaimed attempt or a restarted app builds a new engine.
	_, err = recoveryEngine(provider, cp, &statuses).RunStream(t.Context(), "go", nil)
	require.ErrorAs(t, err, &exhausted)
	assert.Equal(t, 3, provider.requests, "an exhausted step was sent to the provider again")

	// Resume: one more request, at the strictest level, then stop again.
	require.NoError(t, cp.Replace(t.Context(), recoveryEpochCheckpointKey, recoveryEpoch{N: 1}))
	_, err = recoveryEngine(provider, cp, &statuses).RunStream(t.Context(), "go", nil)
	require.ErrorAs(t, err, &exhausted)
	assert.Equal(t, 4, provider.requests)
	assert.Equal(t, llm.RecoveryMinimalStep, provider.strategies[3])

	// A second resume succeeds and the step is checkpointed as usual.
	require.NoError(t, cp.Replace(t.Context(), recoveryEpochCheckpointKey, recoveryEpoch{N: 2}))
	final, err := recoveryEngine(provider, cp, &statuses).RunStream(t.Context(), "go", nil)
	require.NoError(t, err)
	assert.Equal(t, "done", final)
	assert.Equal(t, 5, provider.requests)
	var msg llm.Message
	found, err := cp.Load(t.Context(), assistantCheckpointKey(0), &msg)
	require.NoError(t, err)
	require.True(t, found)

	// The finished step replays from its checkpoint without a request.
	final, err = recoveryEngine(provider, cp, &statuses).RunStream(t.Context(), "go", nil)
	require.NoError(t, err)
	assert.Equal(t, "done", final)
	assert.Equal(t, 5, provider.requests)
}

func TestRecoveryStrategyFollowsTheFailureKind(t *testing.T) {
	t.Parallel()
	for kind, want := range map[llm.OutputLimitKind]llm.RecoveryStrategy{
		llm.OutputLimitReasoning:     llm.RecoveryReduceReasoning,
		llm.OutputLimitToolArguments: llm.RecoverySplitToolCalls,
		llm.OutputLimitText:          llm.RecoveryContinueText,
		llm.OutputLimitUnknown:       llm.RecoveryConcise,
	} {
		provider := &limitedProvider{failures: 1, kind: kind}
		var statuses []InferenceStatus
		final, err := recoveryEngine(provider, replacingCheckpointer{newMapRunCheckpointer()}, &statuses).RunStream(t.Context(), "go", nil)
		require.NoError(t, err, kind)
		assert.Equal(t, "done", final)
		assert.Equal(t, []llm.RecoveryStrategy{llm.RecoveryNone, want}, provider.strategies, kind)
	}
	_, ok := llm.PlanOutputRecovery(llm.OutputLimitReasoning, llm.MaxOutputRecoveryLevel+1)
	assert.False(t, ok)
}

// A step that keeps being cut off (sleep without notice, crash, lost lease)
// leaves tries that never finished. They are counted, announced, and bounded.
func TestRecoveryBoundsInterruptedTries(t *testing.T) {
	t.Parallel()
	cp := replacingCheckpointer{newMapRunCheckpointer()}
	provider := &limitedProvider{}
	seed := func(n int) {
		ledger := stepLedger{Step: 0, TotalTries: n}
		for range n {
			ledger.Tries = append(ledger.Tries, inferenceTry{Outcome: tryStarted})
		}
		require.NoError(t, cp.Replace(t.Context(), recoveryCheckpointKey(0), ledger))
	}

	seed(maxInterruptedTries)
	var statuses []InferenceStatus
	_, err := recoveryEngine(provider, cp, &statuses).RunStream(t.Context(), "go", nil)
	var exhausted *RecoveryExhaustedError
	require.ErrorAs(t, err, &exhausted)
	assert.Equal(t, ExhaustedInterrupted, exhausted.Reason)
	assert.Zero(t, provider.requests)
	assert.Equal(t, []string{"recovery_exhausted"}, phases(statuses))

	// One resume lets the step run again.
	require.NoError(t, cp.Replace(t.Context(), recoveryEpochCheckpointKey, recoveryEpoch{N: 1}))
	statuses = nil
	final, err := recoveryEngine(provider, cp, &statuses).RunStream(t.Context(), "go", nil)
	require.NoError(t, err)
	assert.Equal(t, "done", final)

	cp = replacingCheckpointer{newMapRunCheckpointer()}
	seed(maxInterruptedTries - 1)
	statuses = nil
	_, err = recoveryEngine(provider, cp, &statuses).RunStream(t.Context(), "go", nil)
	require.NoError(t, err)
	require.NotEmpty(t, statuses)
	assert.Equal(t, "resumed", statuses[0].Phase)
	assert.Equal(t, maxInterruptedTries-1, statuses[0].Interrupted)
	assert.Equal(t, maxInterruptedTries, statuses[0].Try)
}

// Stopping a run, or pausing it for sleep, is not a failed try.
func TestRecoveryDoesNotCountCancellation(t *testing.T) {
	t.Parallel()
	cp := replacingCheckpointer{newMapRunCheckpointer()}
	var statuses []InferenceStatus
	for range maxInterruptedTries + 1 {
		ctx, cancel := context.WithCancel(t.Context())
		provider := &limitedProvider{block: func(ctx context.Context) error {
			cancel()
			<-ctx.Done()
			return ctx.Err()
		}}
		_, err := recoveryEngine(provider, cp, &statuses).RunStream(ctx, "go", nil)
		require.ErrorIs(t, err, context.Canceled)
	}
	ledger := loadLedger(t, cp)
	assert.Equal(t, maxInterruptedTries+1, ledger.count(0, tryCancelled))
	final, err := recoveryEngine(&limitedProvider{}, cp, &statuses).RunStream(t.Context(), "go", nil)
	require.NoError(t, err)
	assert.Equal(t, "done", final)
}

// Without a replaceable checkpointer the budget still holds for one run.
func TestRecoveryWithoutPersistenceStillBounds(t *testing.T) {
	t.Parallel()
	provider := &limitedProvider{failures: 10, kind: llm.OutputLimitToolArguments}
	var statuses []InferenceStatus
	_, err := recoveryEngine(provider, nil, &statuses).RunStream(t.Context(), "go", nil)
	var exhausted *RecoveryExhaustedError
	require.ErrorAs(t, err, &exhausted)
	assert.Equal(t, 3, provider.requests)
	assert.Contains(t, err.Error(), "one oversized tool call")
	assert.Contains(t, phases(statuses), "waiting_provider")
}
