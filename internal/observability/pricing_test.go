package observability

import (
	"manifold/internal/signals"
	"math"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func priceFixture() PriceRule {
	return PriceRule{Provider: signals.ProviderOpenAI, Model: "private-model", From: "2020-01-01", Currency: "USD", Input: new(3.0), Output: new(7.0), Cached: new(1.0)}
}

func TestPriceValidation(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*PriceRule){
		"local":    func(r *PriceRule) { r.Provider = signals.ProviderLocal },
		"date":     func(r *PriceRule) { r.From = "2026-02-29" },
		"missing":  func(r *PriceRule) { r.Input = nil },
		"invalid":  func(r *PriceRule) { r.Output = new(math.NaN()) },
		"negative": func(r *PriceRule) { r.Cached = new(-1.0) },
		"large":    func(r *PriceRule) { r.Cached = new(math.Inf(1)) },
		"model":    func(r *PriceRule) { r.Model = "https://private.invalid" },
		"unit":     func(r *PriceRule) { r.Currency = "dollar" },
	} {
		t.Run(name, func(t *testing.T) {
			r := priceFixture()
			change(&r)
			_, err := CompilePrices([]PriceRule{r})
			require.ErrorIs(t, err, ErrQuery)
		})
	}
	_, err := CompilePrices([]PriceRule{priceFixture(), priceFixture()})
	require.Error(t, err)
	_, err = CompilePrices(make([]PriceRule, 33))
	require.Error(t, err)
}

func TestPricingOptInReplayAndRetention(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	h, err := openHistory(ctx, home)
	require.NoError(t, err)
	require.NoError(t, h.write(ctx, time.Now(), []logRecord{historyFixture(t, time.Now())}))
	for _, q := range []string{"DROP TABLE estimate", "PRAGMA user_version=4"} {
		_, err = h.db.ExecContext(ctx, q)
		require.NoError(t, err)
	}
	require.NoError(t, h.db.Close())
	h, err = openHistory(ctx, home)
	require.NoError(t, err)
	defer h.db.Close()
	r := makeRecorder()
	r.history.Store(h)
	rule := priceFixture()
	other := priceFixture()
	other.Model = "second-model"
	other.Currency = "EUR"
	other.Input = new(0.0)
	future := priceFixture()
	future.From = "9999-01-01"
	future.Input = new(99.0)
	book, err := CompilePrices([]PriceRule{rule, other, future})
	require.NoError(t, err)
	*rule.Input = 0
	event := signals.AttemptEnded{
		Attempt: signals.AttemptRef{Call: signals.NewID("call"), Try: 1, Slot: signals.SlotPrimary, Provider: rule.Provider, Model: rule.Model, Billing: signals.BillingUnknown, DirectAPI: true},
		Outcome: signals.OutcomeSuccess, Duration: time.Second,
		Usage: signals.Usage{State: signals.UsageMeasured, Input: 1000000, Cached: 500000, Output: 1000000},
	}
	require.Empty(t, r.prices.Load().estimate(time.Now(), event))
	r.SetPrices(book)
	for _, billing := range []signals.Billing{signals.BillingLocal, signals.BillingSubscription} {
		local := event
		local.Attempt.Billing = billing
		require.Empty(t, book.estimate(time.Now(), local))
	}
	proxy := event
	proxy.Attempt.DirectAPI = false
	require.Empty(t, book.estimate(time.Now(), proxy))
	guessed := event
	guessed.Usage.State = signals.UsageEstimated
	require.Empty(t, book.estimate(time.Now(), guessed))
	var batch []logRecord
	for _, model := range []string{rule.Model, rule.Model, other.Model, "unpriced"} {
		event.Attempt.Model = model
		event.Attempt.Call = signals.NewID("call")
		r.Record(ctx, event)
		require.Zero(t, r.Dropped())
		record := (<-r.queue).record
		require.NotContains(t, string(record.line()), model)
		batch = append(batch, record, record)
	}
	require.NoError(t, h.write(ctx, time.Now(), batch))
	r.SetPrices(nil)
	s, err := r.Overview(ctx, "24h")
	require.NoError(t, err)
	require.Equal(t, int64(5), s.Measured.Attempts)
	require.Equal(t, []CurrencyEstimate{{"EUR", 7.5, 1}, {"USD", 18, 2}}, s.Estimates)
	data, err := os.ReadFile(h.path)
	require.NoError(t, err)
	require.NotContains(t, string(data), "private-model")
	require.NotContains(t, string(data), "second-model")
	require.NoError(t, h.change(ctx, time.Now(), 7, false, true))
	s, err = r.Overview(ctx, "24h")
	require.NoError(t, err)
	require.Empty(t, s.Estimates)
}
