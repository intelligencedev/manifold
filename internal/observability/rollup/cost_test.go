package rollup

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"manifold/internal/signals"
)

func costAttempt(at time.Time, change func(*signals.AttemptEnded)) Attempt {
	ended := signals.AttemptEnded{
		Attempt: signals.AttemptRef{
			Call: signals.NewID("call"), Try: 1, Provider: signals.ProviderOpenAI,
			Slot: signals.SlotPrimary, Billing: signals.BillingMetered, Model: "model-a",
		},
		Outcome: signals.OutcomeSuccess,
		Usage:   signals.Usage{State: signals.UsageMeasured, Input: 1_000_000, Output: 500_000, Cached: 400_000},
	}
	if change != nil {
		change(&ended)
	}
	return Attempt{Time: at, Ended: ended}
}

var (
	january = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	july    = time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)

	rateA = Rate{
		Provider: signals.ProviderOpenAI, Model: "model-a", Currency: "USD",
		EffectiveFrom: january, InputPerMillion: 2, OutputPerMillion: 8, Source: "entered in Settings",
	}
)

func TestEstimateCostPricesMeteredMeasuredAttempts(t *testing.T) {
	t.Parallel()

	got := EstimateCost([]Attempt{costAttempt(july, nil), costAttempt(july, nil)}, []Rate{rateA})

	assert.True(t, got.Available)
	assert.Equal(t, "USD", got.Currency)
	assert.InDelta(t, 12.0, got.Amount, 1e-9, "2 x (1M x 2 + 0.5M x 8) per million")
	assert.Equal(t, uint64(2), got.Priced)
	assert.Equal(t, uint64(2), got.Total)
	assert.Empty(t, got.Unpriced)
	assert.Equal(t, []string{"entered in Settings"}, got.Sources)
}

// A missing price is missing. It is reported with its reason and never
// counted as zero cost.
func TestEstimateCostLeavesOutWhatHasNoPrice(t *testing.T) {
	t.Parallel()

	attempts := []Attempt{
		costAttempt(july, nil),
		costAttempt(july, func(e *signals.AttemptEnded) { e.Attempt.Billing = signals.BillingLocal }),
		costAttempt(july, func(e *signals.AttemptEnded) { e.Attempt.Billing = signals.BillingSubscription }),
		costAttempt(july, func(e *signals.AttemptEnded) { e.Attempt.Billing = signals.BillingUnknown }),
		costAttempt(july, func(e *signals.AttemptEnded) { e.Usage = signals.Usage{} }),
		costAttempt(july, func(e *signals.AttemptEnded) {
			e.Usage = signals.Usage{State: signals.UsageEstimated, Input: 9_000_000}
		}),
		costAttempt(july, func(e *signals.AttemptEnded) { e.Attempt.Model = "model-without-rate" }),
		costAttempt(july, func(e *signals.AttemptEnded) { e.Attempt.Provider = signals.ProviderAnthropic }),
		costAttempt(january.Add(-time.Hour), nil), // before the rate took effect
		costAttempt(july, func(e *signals.AttemptEnded) {
			// A request estimate is never a basis for cost.
			e.Composition = signals.Composition{Estimated: true, ToolSchemas: 50_000_000, SavedToolResults: 1_000_000}
		}),
	}

	got := EstimateCost(attempts, []Rate{rateA})

	assert.True(t, got.Available)
	assert.InDelta(t, 12.0, got.Amount, 1e-9, "two priced attempts; the estimate changes nothing")
	assert.Equal(t, uint64(2), got.Priced)
	assert.Equal(t, uint64(10), got.Total)
	assert.Equal(t, map[Unpriced]uint64{
		UnpricedLocal:          1,
		UnpricedSubscription:   1,
		UnpricedUnknownBilling: 1,
		UnpricedUsage:          2,
		UnpricedNoRate:         3,
	}, got.Unpriced)
}

func TestEstimateCostUsesTheRateInForce(t *testing.T) {
	t.Parallel()

	raised := rateA
	raised.EffectiveFrom = july
	raised.InputPerMillion, raised.OutputPerMillion = 4, 16
	raised.Source = "price list 2026-07"

	got := EstimateCost([]Attempt{
		costAttempt(july.Add(-time.Nanosecond), nil), // old rate: 6
		costAttempt(july, nil),                       // new rate from its first moment: 12
	}, []Rate{raised, rateA})

	assert.InDelta(t, 18.0, got.Amount, 1e-9)
	assert.Equal(t, []string{"entered in Settings", "price list 2026-07"}, got.Sources)
}

func TestEstimateCostPricesCachedInputWhenARateSaysSo(t *testing.T) {
	t.Parallel()

	withCache := rateA
	withCache.HasCachedRate = true
	withCache.CachedInputPerMillion = 0.5

	got := EstimateCost([]Attempt{costAttempt(july, nil)}, []Rate{withCache})

	// 0.6M fresh input x 2 + 0.4M cached x 0.5 + 0.5M output x 8.
	assert.InDelta(t, 1.2+0.2+4.0, got.Amount, 1e-9)

	// Without a cached rate the cached part is ordinary input, not free.
	plain := EstimateCost([]Attempt{costAttempt(july, nil)}, []Rate{rateA})
	assert.InDelta(t, 6.0, plain.Amount, 1e-9)
}

func TestEstimateCostNeverAddsCurrencies(t *testing.T) {
	t.Parallel()

	euro := Rate{
		Provider: signals.ProviderAnthropic, Model: "model-b", Currency: "EUR",
		EffectiveFrom: january, InputPerMillion: 1, OutputPerMillion: 1, Source: "entered in Settings",
	}
	got := EstimateCost([]Attempt{
		costAttempt(july, nil),
		costAttempt(july, func(e *signals.AttemptEnded) {
			e.Attempt.Provider, e.Attempt.Model = signals.ProviderAnthropic, "model-b"
		}),
	}, []Rate{rateA, euro})

	assert.False(t, got.Available, "two currencies have no total")
	assert.Zero(t, got.Amount)
	assert.Empty(t, got.Currency)
	assert.InDelta(t, 6.0, got.ByCurrency["USD"], 1e-9)
	assert.InDelta(t, 1.5, got.ByCurrency["EUR"], 1e-9)
	assert.Equal(t, uint64(2), got.Priced)
}

func TestEstimateCostWithNothingPriced(t *testing.T) {
	t.Parallel()

	got := EstimateCost(nil, []Rate{rateA})
	assert.False(t, got.Available)
	assert.Zero(t, got.Total)

	got = EstimateCost([]Attempt{costAttempt(july, nil)}, nil)
	assert.False(t, got.Available, "no rate: no amount, not a zero amount")
	assert.Equal(t, uint64(1), got.Unpriced[UnpricedNoRate])
}

func TestEstimateCostIgnoresRatesThatAreNotExplicit(t *testing.T) {
	t.Parallel()

	broken := []Rate{
		{Provider: signals.ProviderOpenAI, Model: "model-a", Currency: "usd", EffectiveFrom: january, Source: "s"},
		{Provider: signals.ProviderOpenAI, Model: "model-a", Currency: "DOLLARS", EffectiveFrom: january, Source: "s"},
		{Provider: signals.ProviderOpenAI, Model: "model-a", Currency: "USD", Source: "s"},
		{Provider: signals.ProviderOpenAI, Model: "model-a", Currency: "USD", EffectiveFrom: january},
		{Provider: signals.ProviderOpenAI, Model: "model-a", Currency: "USD", EffectiveFrom: january, Source: "s", InputPerMillion: -1},
		{Provider: "someone", Model: "model-a", Currency: "USD", EffectiveFrom: january, Source: "s"},
		{Provider: signals.ProviderOpenAI, Currency: "USD", EffectiveFrom: january, Source: "s"},
	}

	got := EstimateCost([]Attempt{costAttempt(july, nil)}, broken)

	assert.False(t, got.Available)
	assert.Equal(t, uint64(1), got.Unpriced[UnpricedNoRate])
}

func TestEstimateCostRequiresFinitePrices(t *testing.T) {
	t.Parallel()
	for _, value := range []float64{math.Inf(1), math.NaN(), math.MaxFloat64} {
		rate := rateA
		rate.InputPerMillion = value
		attempt := costAttempt(july, func(e *signals.AttemptEnded) { e.Usage.Input = 2_000_000 })
		got := EstimateCost([]Attempt{attempt}, []Rate{rate})
		assert.False(t, got.Available)
		assert.Zero(t, got.Priced)
		assert.Empty(t, got.ByCurrency)
	}
}
