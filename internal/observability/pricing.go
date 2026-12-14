package observability

import (
	"context"
	"database/sql"
	"math"
	"regexp"
	"time"

	"manifold/internal/observability/rollup"
	"manifold/internal/signals"
)

// PriceRule is a user declaration of metered usage on a direct API.
// An absent cache rate means cached tokens use the input rate.
type PriceRule struct {
	Provider signals.ProviderFamily `json:"provider"`
	Model    string                 `json:"model"`
	From     string                 `json:"from"`
	Currency string                 `json:"currency"`
	Input    *float64               `json:"input"`
	Output   *float64               `json:"output"`
	Cached   *float64               `json:"cached,omitempty"`
}

// PriceBook owns a validated copy. Active requests never acquire a settings
// lock or carry model names through the diagnostics writer.
type PriceBook struct{ rates []rollup.Rate }

var currencyPattern = regexp.MustCompile("^[A-Z]{3}$")

// CompilePrices validates all rates before a settings revision is committed.
func CompilePrices(rules []PriceRule) (*PriceBook, error) {
	if len(rules) > 32 {
		return nil, ErrQuery
	}
	valid := func(p *float64) bool { return p != nil && *p >= 0 && *p <= 1e9 }
	book := &PriceBook{}
	for _, rule := range rules {
		date, err := time.Parse(time.DateOnly, rule.From)
		if err != nil || date.IsZero() || date.Year() < 1 || !currencyPattern.MatchString(rule.Currency) || rule.Model == "" || signals.CleanModel(rule.Model) != rule.Model || !valid(rule.Input) || !valid(rule.Output) || rule.Cached != nil && !valid(rule.Cached) {
			return nil, ErrQuery
		}
		switch rule.Provider {
		case signals.ProviderOpenAI, signals.ProviderAnthropic, signals.ProviderGoogle:
		default:
			return nil, ErrQuery
		}
		for _, r := range book.rates {
			if r.Provider == rule.Provider && r.Model == rule.Model && r.EffectiveFrom.Equal(date) {
				return nil, ErrQuery
			}
		}
		rate := rollup.Rate{Provider: rule.Provider, Model: rule.Model, Currency: rule.Currency, EffectiveFrom: date, Source: "Settings", InputPerMillion: *rule.Input, OutputPerMillion: *rule.Output}
		if rule.Cached != nil {
			rate.HasCachedRate = true
			rate.CachedInputPerMillion = *rule.Cached
		}
		book.rates = append(book.rates, rate)
	}
	return book, nil
}

// SetPrices replaces pricing for subsequent observations only. Historical
// estimates are immutable and never repriced with today's configuration.
func (r *LogRecorder) SetPrices(book *PriceBook) { r.prices.Store(book) }

type charge struct {
	currency string
	amount   float64
}

func (b *PriceBook) estimate(at time.Time, e signals.AttemptEnded) charge {
	if b == nil || len(b.rates) == 0 || !e.Attempt.DirectAPI || e.Usage.Kind() != signals.UsageMeasured {
		return charge{}
	}
	// A matching user-entered rate explicitly declares metered API usage.
	// A known subscription or local source always takes precedence.
	if e.Attempt.Billing == signals.BillingUnknown {
		e.Attempt.Billing = signals.BillingMetered
	}
	c := rollup.EstimateCost([]rollup.Attempt{{Time: at, Ended: e}}, b.rates)
	if !c.Available {
		return charge{}
	}
	return charge{c.Currency, c.Amount}
}

// CurrencyEstimate is never added to a different currency.
type CurrencyEstimate struct {
	Currency string  `json:"currency"`
	Amount   float64 `json:"amount"`
	Priced   int64   `json:"priced"`
}

func (s *Snapshot) readEstimates(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, "SELECT currency,sum(amount),sum(n) FROM estimate WHERE at>=? AND at<=? GROUP BY currency ORDER BY currency", s.Start.Unix(), s.AsOf.Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	var count int64
	for rows.Next() {
		var e CurrencyEstimate
		if err := rows.Scan(&e.Currency, &e.Amount, &e.Priced); err != nil {
			return err
		}
		if !currencyPattern.MatchString(e.Currency) || math.IsNaN(e.Amount) || math.IsInf(e.Amount, 0) || e.Amount < 0 || e.Priced <= 0 || e.Priced > s.Measured.Attempts-count {
			s.Partial = true
			s.Estimates = nil
			return nil
		}
		count += e.Priced
		s.Estimates = append(s.Estimates, e)
	}
	return rows.Err()
}
