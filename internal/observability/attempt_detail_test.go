package observability

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
)

func pricedAttempt(composition signals.Composition) signals.AttemptEnded {
	return signals.AttemptEnded{
		Attempt: signals.AttemptRef{Call: signals.NewID("call"), Try: 1, Slot: signals.SlotPrimary, Provider: signals.ProviderOpenAI, Model: "private-model", Billing: signals.BillingUnknown, DirectAPI: true},
		Outcome: signals.OutcomeSuccess, Duration: time.Second,
		Usage:       signals.Usage{State: signals.UsageMeasured, Input: 1_000_000, Output: 1_000_000},
		Composition: composition,
	}
}

func TestAttemptDetailLinksFrozenCostAndComposition(t *testing.T) {
	t.Parallel()
	ctx := signals.WithCorrelation(t.Context(), signals.Correlation{RunID: signals.NewID("run"), Operation: signals.OperationChat}.ChildSpan())
	h, err := openHistory(ctx, t.TempDir())
	require.NoError(t, err)
	defer h.db.Close()
	r := makeRecorder()
	r.history.Store(h)
	book, err := CompilePrices([]PriceRule{priceFixture()})
	require.NoError(t, err)
	r.SetPrices(book)

	r.Record(ctx, pricedAttempt(signals.Composition{Estimated: true, ToolSchemas: 700, FreshToolResults: 90, SavedToolResults: 400}))
	r.Record(ctx, pricedAttempt(signals.Composition{}))
	r.SetPrices(nil)
	r.Record(ctx, pricedAttempt(signals.Composition{}))
	var batch []logRecord
	for range 3 {
		batch = append(batch, (<-r.queue).record)
	}
	require.NoError(t, h.write(ctx, time.Now(), batch))

	page, err := r.Events(ctx, EventQuery{Window: "1h", Kind: signals.NameAttemptEnded, Run: batch[0].Run, Limit: 10})
	require.NoError(t, err)
	require.Len(t, page.Events, 3)
	byID := map[string]map[string]any{}
	for _, raw := range page.Events {
		require.NotContains(t, string(raw), "private-model")
		var fields map[string]any
		require.NoError(t, json.Unmarshal(raw, &fields))
		byID[fields["event_id"].(string)] = fields
	}
	estimated := byID[batch[0].EventID]
	require.Equal(t, 10.0, estimated["estimated_cost"], "3 + 7 per million, frozen at record time")
	require.Equal(t, "USD", estimated["cost_currency"])
	require.Equal(t, map[string]any{
		"images": 0.0, "tool_schemas": 700.0, "tool_arguments": 0.0, "fresh_tool_results": 90.0,
		"replayed_tool_results": 0.0, "saved_tool_result_tokens": 400.0,
	}, estimated["request_estimates"])
	require.Equal(t, 1_000_000.0, estimated["input_tokens"], "an estimate never changes measured usage")

	missing := byID[batch[1].EventID]
	require.Equal(t, 10.0, missing["estimated_cost"])
	require.NotContains(t, missing, "request_estimates", "no estimate is missing, not zero")

	unpriced := byID[batch[2].EventID]
	require.NotContains(t, unpriced, "estimated_cost")
	require.NotContains(t, unpriced, "cost_currency")

	report, err := r.SupportPreview(ctx, "1h")
	require.NoError(t, err)
	require.Contains(t, report, `"tool_schemas": 700`)
	require.Contains(t, report, `"estimated_cost": 10`)
	require.NotContains(t, report, batch[0].Run)

	snap, err := r.Overview(ctx, "1h")
	require.NoError(t, err)
	require.Equal(t, Outcomes{Ended: 3, Success: 3}, snap.Attempts)
}

func TestSanitizeRejectsForgedCostAndComposition(t *testing.T) {
	t.Parallel()
	ctx := signals.WithCorrelation(t.Context(), signals.Correlation{RunID: signals.NewID("run"), Operation: signals.OperationChat}.ChildSpan())
	base, ok := signalRecord(ctx, pricedAttempt(signals.Composition{Estimated: true, ToolArguments: 5}))
	require.True(t, ok)
	base.setCharge(charge{"EUR", 1.5})
	kept := SanitizeLogLine(base.line())
	require.Contains(t, string(kept), `"estimated_cost":1.5`)
	require.Contains(t, string(kept), `"tool_arguments":5`)

	run, ok := signalRecord(ctx, signals.RunEnded{Mode: signals.ModeStreamed, Outcome: signals.OutcomeSuccess})
	require.True(t, ok)
	for name, change := range map[string]func(*logRecord){
		"other event": func(r *logRecord) {
			*r = run
			r.setCharge(charge{"EUR", 1})
			r.Request = &requestEstimate{ToolSchemas: 3}
		},
		"negative cost":      func(r *logRecord) { r.Cost = new(-1.0) },
		"huge cost":          func(r *logRecord) { r.Cost = new(1e13) },
		"currency":           func(r *logRecord) { r.Currency = "https://x" },
		"no currency":        func(r *logRecord) { r.Currency = "" },
		"unmeasured":         func(r *logRecord) { r.Usage = signals.UsageEstimated },
		"negative estimate":  func(r *logRecord) { r.Request = &requestEstimate{FreshToolResults: -1} },
		"oversized estimate": func(r *logRecord) { r.Request = &requestEstimate{Images: maxEstimate + 1} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := base
			r.Request = &requestEstimate{ToolArguments: 5}
			change(&r)
			line := string(SanitizeLogLine(r.line()))
			if strings.Contains(name, "estimate") || name == "other event" {
				require.NotContains(t, line, "request_estimates")
			}
			if !strings.Contains(name, "estimate") {
				require.NotContains(t, line, "estimated_cost")
				require.NotContains(t, line, "cost_currency")
			}
		})
	}
}

func TestEventsBySeverity(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h, err := openHistory(ctx, t.TempDir())
	require.NoError(t, err)
	defer h.db.Close()
	now := time.Now().UTC().Add(-time.Second)
	var batch []logRecord
	for _, level := range []string{"info", "warn", "error", "debug", "error"} {
		record := historyFixture(t, now)
		record.Level = level
		batch = append(batch, record)
	}
	require.NoError(t, h.write(ctx, now, batch))
	for _, memory := range []bool{true, false} {
		r := makeRecorder()
		if memory {
			r.recent = batch
		} else {
			r.history.Store(h)
		}
		for level, want := range map[string]int{"": 5, "warn": 3, "error": 2} {
			page, err := r.Events(ctx, EventQuery{Window: "1h", Level: level, Limit: 10})
			require.NoError(t, err)
			require.Len(t, page.Events, want, "level %q memory %v", level, memory)
		}
		_, err := r.Events(ctx, EventQuery{Window: "1h", Level: "info", Limit: 10})
		require.ErrorIs(t, err, ErrQuery)
	}
}
