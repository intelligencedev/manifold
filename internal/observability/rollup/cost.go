package rollup

import (
	"math"
	"slices"
	"time"

	"manifold/internal/signals"
)

// Rate is an explicit price for one model of one provider from a date on.
// Rates come from configuration; nothing here assumes one.
type Rate struct {
	Provider signals.ProviderFamily
	Model    string
	// Currency is an ISO 4217 code such as "USD".
	Currency string
	// EffectiveFrom is the first moment the rate applies. The latest rate
	// that is not after an attempt prices it.
	EffectiveFrom time.Time
	// Prices per million tokens.
	InputPerMillion  float64
	OutputPerMillion float64
	// CachedInputPerMillion prices the cached part of the input when
	// HasCachedRate is true. Otherwise cached input is priced as input.
	CachedInputPerMillion float64
	HasCachedRate         bool
	// Source says where the rate came from, for display.
	Source string
}

func (r Rate) valid() bool {
	return r.Provider.Valid() && r.Model != "" && isCurrency(r.Currency) &&
		!r.EffectiveFrom.IsZero() && r.Source != "" &&
		r.InputPerMillion >= 0 && r.OutputPerMillion >= 0 && r.CachedInputPerMillion >= 0
}

func isCurrency(code string) bool {
	if len(code) != 3 {
		return false
	}
	for i := range len(code) {
		if code[i] < 'A' || code[i] > 'Z' {
			return false
		}
	}
	return true
}

// Unpriced is the reason an attempt has no cost estimate.
type Unpriced string

const (
	// UnpricedLocal: the model ran on this machine.
	UnpricedLocal Unpriced = "local"
	// UnpricedSubscription: a flat-rate account; tokens have no price.
	UnpricedSubscription Unpriced = "subscription"
	// UnpricedUnknownBilling: the producer could not tell how it is billed.
	UnpricedUnknownBilling Unpriced = "unknown_billing"
	// UnpricedUsage: usage was estimated or unavailable.
	UnpricedUsage Unpriced = "usage_not_measured"
	// UnpricedNoRate: no rate was in force for that model at that time.
	UnpricedNoRate Unpriced = "no_rate"
)

// Cost is an estimate, never a bill.
type Cost struct {
	// Available is false when nothing was priced, or when priced attempts
	// use more than one currency. Amount is then meaningless; see ByCurrency.
	Available bool
	Amount    float64
	Currency  string
	// ByCurrency holds the estimate per currency. Amounts in different
	// currencies are never added.
	ByCurrency map[string]float64
	// Priced and Total are the priced coverage: Priced of Total attempts.
	Priced uint64
	Total  uint64
	// Unpriced counts the attempts left out, by reason. An attempt without a
	// price is missing from the estimate; it is not free.
	Unpriced map[Unpriced]uint64
	// Sources are the sources of the rates used, sorted.
	Sources []string
}

// EstimateCost prices the attempts that can be priced: metered, with
// measured usage, and with an explicit rate in force at the time of the
// attempt. Request estimates play no part.
func EstimateCost(attempts []Attempt, rates []Rate) Cost {
	cost := Cost{ByCurrency: map[string]float64{}, Unpriced: map[Unpriced]uint64{}}
	for _, a := range attempts {
		cost.Total++
		ref, usage := a.Ended.Attempt, a.Ended.Usage
		switch {
		case ref.Billing == signals.BillingLocal:
			cost.Unpriced[UnpricedLocal]++
			continue
		case ref.Billing == signals.BillingSubscription:
			cost.Unpriced[UnpricedSubscription]++
			continue
		case ref.Billing != signals.BillingMetered:
			cost.Unpriced[UnpricedUnknownBilling]++
			continue
		case usage.Kind() != signals.UsageMeasured:
			cost.Unpriced[UnpricedUsage]++
			continue
		}
		rate, ok := rateFor(rates, ref, a.Time)
		if !ok {
			cost.Unpriced[UnpricedNoRate]++
			continue
		}
		amount := cost.ByCurrency[rate.Currency] + price(usage, rate)
		// A malformed or overflowing rate must not poison the entire JSON
		// snapshot. Treat this attempt as unpriced and keep prior coverage.
		if math.IsInf(amount, 0) || math.IsNaN(amount) {
			cost.Unpriced[UnpricedNoRate]++
			continue
		}
		cost.Priced++
		cost.ByCurrency[rate.Currency] = amount
		if !slices.Contains(cost.Sources, rate.Source) {
			cost.Sources = append(cost.Sources, rate.Source)
		}
	}
	slices.Sort(cost.Sources)
	if len(cost.ByCurrency) == 1 {
		for currency, amount := range cost.ByCurrency {
			cost.Available, cost.Currency, cost.Amount = true, currency, amount
		}
	}
	return cost
}

func rateFor(rates []Rate, ref signals.AttemptRef, at time.Time) (Rate, bool) {
	var best Rate
	found := false
	for _, r := range rates {
		if !r.valid() || r.Provider != ref.Provider || r.Model != ref.Model || r.EffectiveFrom.After(at) {
			continue
		}
		if !found || r.EffectiveFrom.After(best.EffectiveFrom) {
			best, found = r, true
		}
	}
	return best, found
}

func price(u signals.Usage, r Rate) float64 {
	input, cached := float64(u.Input), 0.0
	if r.HasCachedRate {
		cached = float64(u.Cached)
		input -= cached
	}
	return (input*r.InputPerMillion + cached*r.CachedInputPerMillion + float64(u.Output)*r.OutputPerMillion) / 1e6
}
