// Package timing converts between musical time (ticks, bars, beats) and real
// time (seconds, samples).
//
// It is deliberately free of any dependency on the document model so the
// TypeScript mirror in web/agentd-ui/src/lib/studio/time/ can be a
// straightforward port, and so both can be exercised by the shared fixtures in
// testdata/. Everything the engine schedules — note starts, automation ramps,
// loop boundaries, the metronome — resolves through here, so an error is
// audible rather than cosmetic.
package timing

import (
	"math"
	"sort"
)

// PPQ is ticks per quarter note. It matches model.PPQ; the packages are kept
// independent, and the shared fixtures pin them together.
const PPQ = 960

// Curve selects how a tempo is reached from the previous event.
type Curve string

const (
	// CurveStep jumps to the new tempo at the event tick.
	CurveStep Curve = "step"
	// CurveLinear ramps linearly in BPM from the previous event to this one.
	CurveLinear Curve = "linear"
)

// defaultBPM is used when a tempo map is empty. The model rejects an empty map,
// but this package must stay total: a malformed document should not make the
// transport divide by zero.
const defaultBPM = 120.0

// TempoEvent sets the tempo from a tick onward.
type TempoEvent struct {
	Tick  int     `json:"tick"`
	BPM   float64 `json:"bpm"`
	Curve Curve   `json:"curve"`
}

// TempoMap converts ticks to seconds and back across tempo changes and ramps.
//
// Construction precomputes the elapsed seconds at each event, so a lookup is a
// binary search plus one segment evaluation rather than a walk from the start.
// Playback queries this per block, and a long song with many tempo changes
// would otherwise get slower the further into it you are.
type TempoMap struct {
	events []TempoEvent
	// startSeconds[i] is the elapsed time at events[i].Tick.
	startSeconds []float64
}

// NewTempoMap builds a tempo map. Events are copied and sorted, so callers need
// not pre-sort and cannot mutate the map afterwards.
func NewTempoMap(events []TempoEvent) *TempoMap {
	cleaned := make([]TempoEvent, 0, len(events))
	for _, ev := range events {
		if ev.BPM > 0 {
			if ev.Curve != CurveLinear {
				ev.Curve = CurveStep
			}
			cleaned = append(cleaned, ev)
		}
	}
	if len(cleaned) == 0 {
		cleaned = []TempoEvent{{Tick: 0, BPM: defaultBPM, Curve: CurveStep}}
	}
	sort.SliceStable(cleaned, func(i, j int) bool { return cleaned[i].Tick < cleaned[j].Tick })

	m := &TempoMap{events: cleaned, startSeconds: make([]float64, len(cleaned))}
	for i := 1; i < len(cleaned); i++ {
		m.startSeconds[i] = m.startSeconds[i-1] +
			segmentSeconds(cleaned[i-1], cleaned[i], cleaned[i].Tick)
	}
	return m
}

// Events returns a copy of the normalized event list.
func (m *TempoMap) Events() []TempoEvent {
	out := make([]TempoEvent, len(m.events))
	copy(out, m.events)
	return out
}

// BPMAt reports the instantaneous tempo at a tick.
func (m *TempoMap) BPMAt(tick int) float64 {
	i := m.indexAt(tick)
	next := i + 1
	if next >= len(m.events) || m.events[next].Curve != CurveLinear {
		return m.events[i].BPM
	}
	return lerpBPM(m.events[i], m.events[next], tick)
}

// SecondsAt reports elapsed seconds at a tick. Ticks before the first event
// extrapolate at the first tempo, which is what a count-in or pre-roll needs.
func (m *TempoMap) SecondsAt(tick int) float64 {
	if tick < m.events[0].Tick {
		beats := float64(tick-m.events[0].Tick) / PPQ
		return beats * 60.0 / m.events[0].BPM
	}
	i := m.indexAt(tick)
	if i+1 < len(m.events) {
		return m.startSeconds[i] + segmentSeconds(m.events[i], m.events[i+1], tick)
	}
	// Past the last event the tempo is constant.
	beats := float64(tick-m.events[i].Tick) / PPQ
	return m.startSeconds[i] + beats*60.0/m.events[i].BPM
}

// TickAt is the inverse of SecondsAt.
func (m *TempoMap) TickAt(seconds float64) float64 {
	if seconds < 0 {
		return seconds / 60.0 * m.events[0].BPM * PPQ
	}
	// Find the last event starting at or before `seconds`.
	i := sort.Search(len(m.startSeconds), func(k int) bool {
		return m.startSeconds[k] > seconds
	}) - 1
	if i < 0 {
		i = 0
	}
	rest := seconds - m.startSeconds[i]

	if i+1 < len(m.events) && m.events[i+1].Curve == CurveLinear {
		return float64(m.events[i].Tick) + rampTicksForSeconds(m.events[i], m.events[i+1], rest)
	}
	return float64(m.events[i].Tick) + rest*m.events[i].BPM/60.0*PPQ
}

// SamplesAt converts a tick to a sample position, rounding to nearest. The
// engine schedules on integer samples, so the rounding belongs here rather than
// at each call site where it would be applied inconsistently.
func (m *TempoMap) SamplesAt(tick int, sampleRate int) int64 {
	return int64(math.Round(m.SecondsAt(tick) * float64(sampleRate)))
}

// TickAtSample is the inverse of SamplesAt.
func (m *TempoMap) TickAtSample(sample int64, sampleRate int) float64 {
	return m.TickAt(float64(sample) / float64(sampleRate))
}

// indexAt returns the index of the last event at or before tick.
func (m *TempoMap) indexAt(tick int) int {
	i := sort.Search(len(m.events), func(k int) bool {
		return m.events[k].Tick > tick
	}) - 1
	if i < 0 {
		return 0
	}
	return i
}

func lerpBPM(from, to TempoEvent, tick int) float64 {
	span := to.Tick - from.Tick
	if span <= 0 {
		return to.BPM
	}
	x := float64(tick-from.Tick) / float64(span)
	if x < 0 {
		x = 0
	} else if x > 1 {
		x = 1
	}
	return from.BPM + (to.BPM-from.BPM)*x
}

// segmentSeconds returns the elapsed time from `from.Tick` to `tick`, where
// `tick` lies within the segment ending at `to`.
//
// For a step segment the tempo is constant. For a linear ramp the tempo is
// b(x) = b0 + (b1-b0)x over the segment, and elapsed time is the integral of
// 60/b(x) dx scaled by the segment's beat length:
//
//	t(x) = (60 * beats / (b1-b0)) * ln( (b0 + (b1-b0)x) / b0 )
//
// The average-BPM and midpoint approximations are close for gentle ramps and
// drift audibly over a long accelerando, which is precisely the case a DAW must
// render identically every time.
func segmentSeconds(from, to TempoEvent, tick int) float64 {
	span := to.Tick - from.Tick
	if span <= 0 {
		return 0
	}
	if tick > to.Tick {
		tick = to.Tick
	}
	beatsTotal := float64(span) / PPQ
	x := float64(tick-from.Tick) / float64(span)

	if to.Curve != CurveLinear || approxEqual(from.BPM, to.BPM) {
		// Step, or a "ramp" whose endpoints match: the exact formula has a
		// removable singularity at b1 == b0, so take the constant-tempo form.
		return beatsTotal * x * 60.0 / from.BPM
	}

	delta := to.BPM - from.BPM
	return 60.0 * beatsTotal / delta * math.Log((from.BPM+delta*x)/from.BPM)
}

// rampTicksForSeconds inverts segmentSeconds within a linear ramp: given
// elapsed seconds from the segment start, return the tick offset.
//
// Inverting t(x) gives x = (b0 * (exp(t*delta / (60*beats)) - 1)) / delta.
func rampTicksForSeconds(from, to TempoEvent, seconds float64) float64 {
	span := to.Tick - from.Tick
	if span <= 0 {
		return 0
	}
	beatsTotal := float64(span) / PPQ
	if approxEqual(from.BPM, to.BPM) {
		return seconds * from.BPM / 60.0 * PPQ
	}
	delta := to.BPM - from.BPM
	x := from.BPM * (math.Exp(seconds*delta/(60.0*beatsTotal)) - 1) / delta
	return x * float64(span)
}

func approxEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-12
}
