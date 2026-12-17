package observability

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"manifold/internal/observability/rollup"
	"manifold/internal/signals"
)

// ErrQuery indicates unsupported bounds or a malformed cursor.
var ErrQuery = errors.New("invalid diagnostics query")

var windows = map[string]struct{ period, step time.Duration }{
	"1h":  {time.Hour, time.Minute},
	"24h": {24 * time.Hour, 30 * time.Minute},
	"7d":  {7 * 24 * time.Hour, 4 * time.Hour},
	"30d": {30 * 24 * time.Hour, 24 * time.Hour},
}

// Snapshot contains observations in one half-open time window. A nil rate
// or latency means there were too few samples to display the measure.
type Snapshot struct {
	Lifecycle      *AppActivity       `json:"lifecycle,omitempty"`
	Estimates      []CurrencyEstimate `json:"estimates,omitempty"`
	Coverage       RecordingCoverage  `json:"coverage"`
	Browser        []BrowserSummary   `json:"browser"`
	Tools          []ToolSummary      `json:"tools"`
	AsOf           time.Time          `json:"asOf"`
	RequestedStart time.Time          `json:"requestedStart"`
	Start          time.Time          `json:"start"`
	Resolution     int                `json:"resolutionSeconds"`
	Partial        bool               `json:"partial"`
	Persistent     bool               `json:"persistent"`
	Degraded       bool               `json:"degraded"`
	Dropped        uint64             `json:"dropped"`
	Queued         int                `json:"queued"`
	Bytes          int64              `json:"bytes"`
	Oldest         *time.Time         `json:"oldest,omitempty"`
	Latest         *time.Time         `json:"latest,omitempty"`
	Runs           Outcomes           `json:"runs"`
	SuccessRate    *float64           `json:"successRate"`
	FirstVisible   Latency            `json:"firstVisible"`
	Providers      []ProviderUsage    `json:"providers"`
	Attempts       Outcomes           `json:"attempts"`
	Measured       Counts             `json:"measured"`
	Estimated      Counts             `json:"estimated"`
	Missing        int64              `json:"missingUsage"`
	Points         []Point            `json:"points"`
}

// AppActivity counts observed transitions in the selected window. A start
// and its completion can fall in different windows. Do not infer crashes by
// subtracting the two counts.
type AppActivity struct {
	Starts           int64    `json:"starts"`
	Launches         Outcomes `json:"launches"`
	Startup          Latency  `json:"startup"`
	Hides            int64    `json:"hides"`
	Shows            int64    `json:"shows"`
	Handoffs         int64    `json:"handoffs"`
	TrayFailures     int64    `json:"trayFailures"`
	Sleeps           int64    `json:"sleeps"`
	Wakes            int64    `json:"wakes"`
	ShutdownsStarted int64    `json:"shutdownsStarted"`
}

// BrowserSummary counts partial reads and stale failures as subsets.
type BrowserSummary struct {
	Driver  signals.BrowserDriver `json:"driver"`
	Action  signals.BrowserAction `json:"action"`
	Partial int64                 `json:"partial"`
	Stale   int64                 `json:"stale"`
	Outcomes
	Latency
}

type browserKey struct {
	driver signals.BrowserDriver
	action signals.BrowserAction
}

func splitBrowserDimension(value string) (browserKey, string, bool) {
	driver, rest, _ := strings.Cut(value, "/")
	action, flag, _ := strings.Cut(rest, "/")
	k := browserKey{signals.BrowserDriver(driver), signals.BrowserAction(action)}
	return k, flag, k.driver.Valid() && k.action.Valid() && (flag == "" || flag == "partial" || flag == "stale")
}

type ToolSummary struct {
	Class signals.ToolClass `json:"class"`
	Outcomes
	Latency
}

type Point struct {
	Coverage     RecordingCoverage `json:"coverage"`
	At           time.Time         `json:"at"`
	Observed     bool              `json:"observed"`
	Runs         Outcomes          `json:"runs"`
	FirstVisible Latency           `json:"firstVisible"`
}
type Outcomes struct {
	Ended     int64 `json:"ended"`
	Success   int64 `json:"success"`
	Failed    int64 `json:"failed"`
	Timeout   int64 `json:"timeout"`
	Cancelled int64 `json:"cancelled"`
}
type Latency struct {
	Median  *float64 `json:"medianSeconds"`
	P95     *float64 `json:"p95Seconds"`
	Samples uint64   `json:"samples"`
}
type Counts struct {
	Attempts  int64 `json:"attempts"`
	Input     int64 `json:"input"`
	Output    int64 `json:"output"`
	Cached    int64 `json:"cached"`
	Reasoning int64 `json:"reasoning"`
}
type ProviderUsage struct {
	Provider signals.ProviderFamily `json:"provider"`
	Counts
}

func (o *Outcomes) add(outcome signals.Outcome, n int64) {
	switch outcome {
	case signals.OutcomeSuccess:
		o.Success += n
	case signals.OutcomeFailed:
		o.Failed += n
	case signals.OutcomeTimeout:
		o.Timeout += n
	case signals.OutcomeCancelled:
		o.Cancelled += n
	default:
		return
	}
	o.Ended += n
}

func (c *Counts) add(row Counts) {
	c.Attempts += row.Attempts
	c.Input += row.Input
	c.Output += row.Output
	c.Cached += row.Cached
	c.Reasoning += row.Reasoning
}

func latency(h *rollup.Histogram) Latency {
	l := Latency{Samples: h.Count}
	if q, ok := h.Quantile(.5); ok && !q.Overflow {
		l.Median = &q.Value
	}
	if q, ok := h.Quantile(.95); ok && !q.Overflow {
		l.P95 = &q.Value
	}
	return l
}

// Overview reads compact counters independently of detail and trace retention.
func (r *LogRecorder) Overview(ctx context.Context, window string) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	w, ok := windows[window]
	if !ok {
		return Snapshot{}, ErrQuery
	}
	now := time.Now().UTC()
	start := now.Add(-w.period).Truncate(w.step)
	s := Snapshot{AsOf: now, RequestedStart: now.Add(-w.period), Start: start, Resolution: int(w.step / time.Second),
		Degraded: r.degraded.Load(), Dropped: r.Dropped(), Queued: len(r.queue), Tools: []ToolSummary{}, Providers: []ProviderUsage{}}
	h := r.history.Load()
	if h == nil {
		s.Partial = true
		s.Points = []Point{}
		return s, nil
	}
	s.Persistent = true
	if st, err := os.Stat(h.path); err == nil {
		s.Bytes = st.Size()
	}
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	// Hold the single history connection for this bounded read so a clear
	// cannot split the coverage, receipt and event queries across revisions.
	conn, err := h.db.Conn(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	defer conn.Close()
	var oldest, latest int64
	if err := conn.QueryRowContext(ctx, "SELECT coalesce(min(at),0),coalesce(max(at),0) FROM receipt").Scan(&oldest, &latest); err != nil {
		return Snapshot{}, err
	}
	if oldest > 0 {
		from, to := time.UnixMicro(oldest).UTC(), time.UnixMicro(latest).UTC()
		s.Oldest, s.Latest = &from, &to
	}

	var activity AppActivity
	startup := rollup.NewDurationHistogram()
	browserHist := map[browserKey]*rollup.Histogram{}
	toolHist := map[signals.ToolClass]*rollup.Histogram{}
	hist := make([]*rollup.Histogram, 0, 61)
	for at := start; at.Before(now); at = at.Add(w.step) {
		s.Points = append(s.Points, Point{At: at})
		hist = append(hist, rollup.NewDurationHistogram())
	}
	if err := s.readCoverage(ctx, conn); err != nil {
		return Snapshot{}, err
	}
	s.Partial = s.Degraded || s.Dropped != 0 || s.Coverage.Sampled < s.Coverage.Minutes
	rows, err := conn.QueryContext(ctx, "SELECT at,event,outcome,family,usage,band,n,input,output,cached,reasoning FROM bucket WHERE at>=? AND at<=? ORDER BY at,family", start.Unix(), now.Unix())
	if err != nil {
		return Snapshot{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		var name signals.Name
		var outcome signals.Outcome
		var dimension string
		var usage signals.UsageState
		var band int
		var c Counts
		if err := rows.Scan(&at, &name, &outcome, &dimension, &usage, &band, &c.Attempts, &c.Input, &c.Output, &c.Cached, &c.Reasoning); err != nil {
			return Snapshot{}, err
		}
		i := int(time.Unix(at, 0).Sub(start) / w.step)
		if i < 0 || i >= len(hist) || c.Attempts <= 0 {
			continue
		}
		p := &s.Points[i]
		p.Observed = true
		switch name {
		case signals.NameRunEnded:
			p.Runs.add(outcome, c.Attempts)
			s.Runs.add(outcome, c.Attempts)
		case signals.NameRunFirstVisible:
			fillBand(hist[i], band, c.Attempts)
		case signals.NameBrowserEnded:
			key, flag, valid := splitBrowserDimension(dimension)
			if !valid {
				continue
			}
			index := slices.IndexFunc(s.Browser, func(row BrowserSummary) bool { return row.Driver == key.driver && row.Action == key.action })
			if index < 0 {
				index = len(s.Browser)
				s.Browser = append(s.Browser, BrowserSummary{Driver: key.driver, Action: key.action})
				browserHist[key] = rollup.NewDurationHistogram()
			}
			row := &s.Browser[index]
			row.add(outcome, c.Attempts)
			if flag == "partial" {
				row.Partial += c.Attempts
			} else if flag == "stale" {
				row.Stale += c.Attempts
			}
			fillBand(browserHist[key], band, c.Attempts)
		case signals.NameToolEnded:
			class := signals.ToolClass(dimension)
			if !class.Valid() {
				continue
			}
			index := slices.IndexFunc(s.Tools, func(row ToolSummary) bool { return row.Class == class })
			if index < 0 {
				index = len(s.Tools)
				s.Tools = append(s.Tools, ToolSummary{Class: class})
				toolHist[class] = rollup.NewDurationHistogram()
			}
			s.Tools[index].add(outcome, c.Attempts)
			fillBand(toolHist[class], band, c.Attempts)
		case signals.NameAttemptEnded:
			family := signals.ProviderFamily(dimension)
			s.Attempts.add(outcome, c.Attempts)
			switch usage {
			case signals.UsageMeasured:
				s.Measured.add(c)
				if !family.Valid() {
					family = signals.ProviderOther
				}
				index := slices.IndexFunc(s.Providers, func(p ProviderUsage) bool { return p.Provider == family })
				if index < 0 {
					index = len(s.Providers)
					s.Providers = append(s.Providers, ProviderUsage{Provider: family})
				}
				s.Providers[index].add(c)
			case signals.UsageEstimated:
				s.Estimated.add(c)
			default:
				s.Missing += c.Attempts
			}
		default:
			if activity.add(name, outcome, c.Attempts, band, startup) {
				s.Lifecycle = &activity
			}
		}
	}
	if err := rows.Err(); err != nil {
		return Snapshot{}, err
	}
	if err := s.readEstimates(ctx, conn); err != nil {
		return Snapshot{}, err
	}
	if denominator := s.Runs.Ended - s.Runs.Cancelled; denominator > 0 {
		rate := float64(s.Runs.Success) / float64(denominator)
		s.SuccessRate = &rate
	}
	if s.Lifecycle != nil {
		s.Lifecycle.Startup = latency(startup)
	}
	for i, row := range s.Browser {
		s.Browser[i].Latency = latency(browserHist[browserKey{row.Driver, row.Action}])
	}
	for i, tool := range s.Tools {
		s.Tools[i].Latency = latency(toolHist[tool.Class])
	}
	all := rollup.NewDurationHistogram()
	for i, part := range hist {
		if !s.Points[i].Observed {
			s.Partial = true
		}
		s.Points[i].FirstVisible = latency(part)
		if err := all.Merge(part); err != nil {
			return Snapshot{}, err
		}
	}
	s.FirstVisible = latency(all)
	return s, nil
}

func (a *AppActivity) add(name signals.Name, outcome signals.Outcome, n int64, band int, startup *rollup.Histogram) bool {
	switch name {
	case signals.NameLaunchStarted:
		a.Starts += n
	case signals.NameLaunchEnded:
		a.Launches.add(outcome, n)
		if outcome == signals.OutcomeSuccess {
			fillBand(startup, band, n)
		}
	case signals.NameWindowHidden:
		a.Hides += n
	case signals.NameWindowShown:
		a.Shows += n
	case signals.NameLaunchForwarded:
		a.Handoffs += n
	case signals.NameTrayUnavailable:
		a.TrayFailures += n
	case signals.NameSleepStarted:
		a.Sleeps += n
	case signals.NameWakeObserved:
		a.Wakes += n
	case signals.NameShutdownStarted:
		a.ShutdownsStarted += n
	default:
		return false
	}
	return true
}

func fillBand(h *rollup.Histogram, band int, count int64) {
	if band < 0 || band > len(h.Counts) || count < 1 {
		return
	}
	n := uint64(count)
	h.Count += n
	if band == len(h.Counts) {
		h.Overflow += n
	} else {
		h.Counts[band] += n
	}
}

// RecordingCoverage counts distinct UTC minutes in which the diagnostics
// writer committed, including idle heartbeats. It does not measure uptime.
type RecordingCoverage struct {
	Sampled int `json:"sampled"`
	Minutes int `json:"minutes"`
}

func (s *Snapshot) readCoverage(ctx context.Context, conn *sql.Conn) error {
	for i := range s.Points {
		point := &s.Points[i]
		duration := min(s.AsOf.Sub(point.At), time.Duration(s.Resolution)*time.Second)
		point.Coverage.Minutes = int((duration + time.Minute - 1) / time.Minute)
		s.Coverage.Minutes += point.Coverage.Minutes
	}
	start := s.Start.Unix()
	// At most 61 index ranges. Grouping the entire minute table by a
	// calculated expression would sort up to 43,201 rows on every refresh.
	rows, err := conn.QueryContext(ctx, `WITH RECURSIVE periods(i,at) AS (
  VALUES(0,?1) UNION ALL SELECT i+1,at+?2 FROM periods WHERE i+1<?3
 )
 SELECT i,(SELECT count(*) FROM coverage AS c
  WHERE c.at>=periods.at AND c.at<min(periods.at+?2,?4)) FROM periods`,
		start, s.Resolution, len(s.Points), s.AsOf.Unix()+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var index, count int
		if err := rows.Scan(&index, &count); err != nil {
			return err
		}
		if index < 0 || index >= len(s.Points) {
			continue
		}
		if count > s.Points[index].Coverage.Minutes {
			return ErrQuery
		}
		s.Points[index].Coverage.Sampled = count
		s.Coverage.Sampled += count
	}
	return rows.Err()
}
