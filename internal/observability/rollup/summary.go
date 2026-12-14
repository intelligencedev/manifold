package rollup

import (
	"time"

	"manifold/internal/signals"
)

// Tokens are token counts of one usage state. Cached and Reasoning are parts
// of Input and Output, not additions to them.
type Tokens struct {
	Input     int64
	Output    int64
	Cached    int64
	Reasoning int64
}

// UsageTotals keeps provider usage by where it came from. Measured,
// estimated and unavailable are never combined.
type UsageTotals struct {
	Measured  Tokens
	Estimated Tokens
	// The number of ended attempts in each state. Unavailable attempts have
	// no tokens; they are missing, not zero.
	MeasuredAttempts    uint64
	EstimatedAttempts   uint64
	UnavailableAttempts uint64
}

// Attempt is one ended provider attempt, kept once.
type Attempt struct {
	Time        time.Time
	Correlation signals.Correlation
	Ended       signals.AttemptEnded
}

// Summary reduces recorded entries to the quantities of the catalog. Create
// one with [NewSummary], feed it entries in the order they were recorded and
// read the fields. It is not safe for concurrent use.
//
// A fact is counted once, whatever is delivered: a run starts once and ends
// once per run id, and an attempt ends once per (call, try). A repeated
// delivery adds to Duplicates and to nothing else. Counts, distributions and
// usage include only entries whose time lies in the window; the gauges and
// the memory of what was already seen follow every entry.
type Summary struct {
	window           Interval
	Hides            uint64
	Shows            uint64
	Handoffs         uint64
	TrayFailures     uint64
	ShutdownsStarted uint64
	SleepStarts      uint64
	Wakes            uint64
	SleepSeconds     *Histogram

	// RunsStarted counts runs by acceptance time.
	RunsStarted uint64
	// RunsEnded counts runs by finish time and outcome.
	RunsEnded map[signals.Outcome]uint64
	// RunsEndedByMode counts ended runs by how their answer arrived.
	RunsEndedByMode map[signals.ResponseMode]uint64
	// RunsResumed counts ended runs that continued after an interruption.
	// Their durations are in none of the histograms below.
	RunsResumed uint64

	// Durations of ended runs that were not resumed, in seconds.
	Wall      *Histogram
	Execution *Histogram
	QueueWait *Histogram
	HumanWait *Histogram
	// FirstVisible is the WebView-clock time to first rendered text, by mode.
	FirstVisible map[signals.ResponseMode]*Histogram

	// AttemptsEnded counts provider attempts by outcome.
	AttemptsEnded map[signals.Outcome]uint64
	// AttemptSeconds is the Go-clock time of each attempt.
	AttemptSeconds *Histogram
	// FirstContent is the Go-clock time to the first content delta.
	FirstContent *Histogram
	// Usage is provider usage, once per attempt.
	Usage UsageTotals
	// Attempts are the ended attempts in the window, for per-attempt detail
	// such as the request estimate, and for [EstimateCost].
	Attempts []Attempt

	// LaunchesStarted and LaunchesEnded count app launches.
	LaunchesStarted uint64
	LaunchesEnded   map[signals.Outcome]uint64
	LaunchSeconds   *Histogram
	// PhaseSeconds is the time of each launch phase.
	PhaseSeconds map[signals.LaunchPhase]*Histogram
	// SetupSteps counts tries of each setup step by outcome.
	SetupSteps   map[signals.SetupStep]map[signals.Outcome]uint64
	SetupSeconds map[signals.SetupStep]*Histogram

	// Duplicates counts repeated deliveries of a fact that was already
	// counted. Invalid counts entries that break the contract.
	Duplicates uint64
	Invalid    uint64

	started      map[string]struct{}
	ended        map[string]struct{}
	firstVisible map[string]struct{}
	attempts     map[attemptKey]struct{}
	firstContent map[attemptKey]struct{}
	active       map[string]signals.RunState
}

type attemptKey struct {
	call string
	try  int
}

// NewSummary returns an empty summary of the entries in window. The zero
// window means every entry.
func NewSummary(window Interval) *Summary {
	return &Summary{
		window:          window,
		RunsEnded:       map[signals.Outcome]uint64{},
		RunsEndedByMode: map[signals.ResponseMode]uint64{},
		Wall:            NewDurationHistogram(),
		Execution:       NewDurationHistogram(),
		QueueWait:       NewDurationHistogram(),
		HumanWait:       NewDurationHistogram(),
		FirstVisible:    map[signals.ResponseMode]*Histogram{},
		AttemptsEnded:   map[signals.Outcome]uint64{},
		AttemptSeconds:  NewDurationHistogram(),
		FirstContent:    NewDurationHistogram(),
		LaunchesEnded:   map[signals.Outcome]uint64{},
		SleepSeconds:    NewDurationHistogram(),
		LaunchSeconds:   NewDurationHistogram(),
		PhaseSeconds:    map[signals.LaunchPhase]*Histogram{},
		SetupSteps:      map[signals.SetupStep]map[signals.Outcome]uint64{},
		SetupSeconds:    map[signals.SetupStep]*Histogram{},
		started:         map[string]struct{}{},
		ended:           map[string]struct{}{},
		firstVisible:    map[string]struct{}{},
		attempts:        map[attemptKey]struct{}{},
		firstContent:    map[attemptKey]struct{}{},
		active:          map[string]signals.RunState{},
	}
}

// Apply counts one entry.
func (s *Summary) Apply(e signals.Entry) {
	if signals.Validate(e) != nil {
		s.Invalid++
		return
	}
	counted := s.window.IsZero() || s.window.Contains(e.Time)
	run := e.Correlation.RunID

	switch event := e.Event.(type) {
	case signals.WindowHidden:
		if counted {
			s.Hides++
		}
	case signals.WindowShown:
		if counted {
			s.Shows++
		}
	case signals.LaunchForwarded:
		if counted {
			s.Handoffs++
		}
	case signals.TrayUnavailable:
		if counted {
			s.TrayFailures++
		}
	case signals.ShutdownStarted:
		if counted {
			s.ShutdownsStarted++
		}
	case signals.SleepStarted:
		if counted {
			s.SleepStarts++
		}
	case signals.WakeObserved:
		if counted {
			s.Wakes++
			if event.Duration > 0 {
				s.SleepSeconds.ObserveDuration(event.Duration)
			}
		}
	case signals.LaunchStarted:
		if counted {
			s.LaunchesStarted++
		}
	case signals.LaunchPhaseEnded:
		if counted {
			observe(s.PhaseSeconds, event.Phase, event.Duration)
		}
	case signals.LaunchEnded:
		if counted {
			s.LaunchesEnded[event.Outcome]++
			s.LaunchSeconds.ObserveDuration(event.Duration)
		}
	case signals.SetupStepEnded:
		if counted {
			if s.SetupSteps[event.Step] == nil {
				s.SetupSteps[event.Step] = map[signals.Outcome]uint64{}
			}
			s.SetupSteps[event.Step][event.Outcome]++
			observe(s.SetupSeconds, event.Step, event.Duration)
		}

	case signals.RunStarted:
		if !first(s, s.started, run) {
			return
		}
		if _, over := s.ended[run]; !over {
			s.active[run] = signals.RunExecuting
		}
		if counted {
			s.RunsStarted++
		}
	case signals.RunStateChanged:
		// A state for a run that already ended arrives late and is ignored.
		if _, over := s.ended[run]; !over {
			s.active[run] = event.State
		}
	case signals.RunFirstVisible:
		if first(s, s.firstVisible, run) && counted {
			observe(s.FirstVisible, event.Mode, event.Duration)
		}
	case signals.RunEnded:
		if !first(s, s.ended, run) {
			return
		}
		delete(s.active, run)
		if counted {
			s.endRun(event)
		}

	case signals.AttemptFirstContent:
		key := attemptKey{event.Attempt.Call, event.Attempt.Try}
		if first(s, s.firstContent, key) && counted {
			s.FirstContent.ObserveDuration(event.Duration)
		}
	case signals.AttemptEnded:
		key := attemptKey{event.Attempt.Call, event.Attempt.Try}
		if first(s, s.attempts, key) && counted {
			s.endAttempt(e, event)
		}
	}
}

func (s *Summary) endRun(event signals.RunEnded) {
	s.RunsEnded[event.Outcome]++
	if event.Mode != "" {
		s.RunsEndedByMode[event.Mode]++
	}
	if event.Resumed {
		s.RunsResumed++
		return
	}
	s.Wall.ObserveDuration(event.Wall)
	// Record a distribution of measured intervals only. Absent components
	// include recoveries for which we know the wall time alone.
	if event.Active > 0 {
		s.Execution.ObserveDuration(event.Active)
	}
	if event.QueueWait > 0 {
		s.QueueWait.ObserveDuration(event.QueueWait)
	}
	if event.HumanWait > 0 {
		s.HumanWait.ObserveDuration(event.HumanWait)
	}
}

func (s *Summary) endAttempt(e signals.Entry, event signals.AttemptEnded) {
	s.AttemptsEnded[event.Outcome]++
	s.AttemptSeconds.ObserveDuration(event.Duration)
	s.Attempts = append(s.Attempts, Attempt{Time: e.Time, Correlation: e.Correlation, Ended: event})

	u := event.Usage
	switch u.Kind() {
	case signals.UsageMeasured:
		s.Usage.MeasuredAttempts++
		s.Usage.Measured.add(u)
	case signals.UsageEstimated:
		s.Usage.EstimatedAttempts++
		s.Usage.Estimated.add(u)
	default:
		s.Usage.UnavailableAttempts++
	}
}

func (t *Tokens) add(u signals.Usage) {
	t.Input += u.Input
	t.Output += u.Output
	t.Cached += u.Cached
	t.Reasoning += u.Reasoning
}

// first reports whether key is new to seen, and remembers it. A repeated key
// is a duplicate delivery.
func first[K comparable](s *Summary, seen map[K]struct{}, key K) bool {
	if _, dup := seen[key]; dup {
		s.Duplicates++
		return false
	}
	seen[key] = struct{}{}
	return true
}

func observe[K comparable](by map[K]*Histogram, key K, d time.Duration) {
	h := by[key]
	if h == nil {
		h = NewDurationHistogram()
		by[key] = h
	}
	h.ObserveDuration(d)
}

// Ended returns the number of runs that ended in the window, cancellations
// included.
func (s *Summary) Ended() uint64 {
	var n uint64
	for _, count := range s.RunsEnded {
		n += count
	}
	return n
}

// SuccessRate returns successes / (successes + failures + timeouts). It
// reports false when that denominator is zero; a rate is then not shown.
// Cancelled runs are in neither part.
func (s *Summary) SuccessRate() (rate float64, ok bool) {
	success := s.RunsEnded[signals.OutcomeSuccess]
	total := success + s.RunsEnded[signals.OutcomeFailed] + s.RunsEnded[signals.OutcomeTimeout]
	if total == 0 {
		return 0, false
	}
	return float64(success) / float64(total), true
}

// Active returns the number of runs that started and have not ended, as of
// the last entry applied.
func (s *Summary) Active() int { return len(s.active) }

// Waiting returns the number of active runs that are queued or waiting for a
// person, as of the last entry applied.
func (s *Summary) Waiting() int {
	n := 0
	for _, state := range s.active {
		if state.Waiting() {
			n++
		}
	}
	return n
}
