package timing

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

const eps = 1e-9

func TestConstantTempo(t *testing.T) {
	t.Parallel()

	// 120 BPM: a quarter note is 0.5 s, so one PPQ tick is 0.5/960 s.
	m := NewTempoMap([]TempoEvent{{Tick: 0, BPM: 120, Curve: CurveStep}})

	require.InDelta(t, 0.0, m.SecondsAt(0), eps)
	require.InDelta(t, 0.5, m.SecondsAt(PPQ), eps)
	require.InDelta(t, 2.0, m.SecondsAt(4*PPQ), eps)

	// Round trip.
	require.InDelta(t, float64(4*PPQ), m.TickAt(2.0), 1e-6)
}

func TestStepTempoChange(t *testing.T) {
	t.Parallel()

	// 120 BPM for one bar (4 quarters = 2 s), then 240 BPM (quarter = 0.25 s).
	m := NewTempoMap([]TempoEvent{
		{Tick: 0, BPM: 120, Curve: CurveStep},
		{Tick: 4 * PPQ, BPM: 240, Curve: CurveStep},
	})

	require.InDelta(t, 2.0, m.SecondsAt(4*PPQ), eps)
	require.InDelta(t, 2.25, m.SecondsAt(5*PPQ), eps)
	require.InDelta(t, 3.0, m.SecondsAt(8*PPQ), eps)

	require.InDelta(t, float64(5*PPQ), m.TickAt(2.25), 1e-6)
	require.InDelta(t, float64(8*PPQ), m.TickAt(3.0), 1e-6)
}

// TestLinearRampIsExactlyIntegrated is the heart of this package.
//
// Over a linear ramp the tempo is b(x) = b0 + (b1-b0)x for x in [0,1], and the
// elapsed time is the integral of 60/b(x) — which evaluates to
// (60*L/PPQ) * ln(b1/b0) / (b1-b0), not the midpoint or average-BPM
// approximation. The naive forms are close for gentle ramps and drift audibly
// over a long accelerando, which is exactly the case a DAW must get right.
func TestLinearRampIsExactlyIntegrated(t *testing.T) {
	t.Parallel()

	const (
		b0     = 60.0
		b1     = 180.0
		beats  = 8.0
		length = int(beats) * PPQ
	)
	m := NewTempoMap([]TempoEvent{
		{Tick: 0, BPM: b0, Curve: CurveStep},
		{Tick: length, BPM: b1, Curve: CurveLinear},
	})

	want := 60.0 * beats * math.Log(b1/b0) / (b1 - b0)
	require.InDelta(t, want, m.SecondsAt(length), 1e-9)

	// The approximations this rejects, shown to be materially different:
	averageBPM := 60.0 * beats / ((b0 + b1) / 2)
	midpoint := 60.0 * beats / math.Sqrt(b0*b1)
	require.Greater(t, math.Abs(want-averageBPM), 0.05,
		"average-BPM approximation should differ enough to matter")
	require.Greater(t, math.Abs(want-midpoint), 1e-6,
		"geometric-mean approximation should differ from the exact integral")

	// Round trip through the ramp.
	require.InDelta(t, float64(length), m.TickAt(want), 1e-6)
}

func TestRampIsMonotonicAndContinuous(t *testing.T) {
	t.Parallel()

	m := NewTempoMap([]TempoEvent{
		{Tick: 0, BPM: 90, Curve: CurveStep},
		{Tick: 4 * PPQ, BPM: 150, Curve: CurveLinear},
		{Tick: 8 * PPQ, BPM: 150, Curve: CurveStep},
	})

	prev := -1.0
	for tick := 0; tick <= 8*PPQ; tick += 37 {
		got := m.SecondsAt(tick)
		require.Greater(t, got, prev, "time must advance with ticks (tick=%d)", tick)
		require.InDelta(t, float64(tick), m.TickAt(got), 1e-4, "round trip at tick=%d", tick)
		prev = got
	}
}

// TestEqualTempoRampDegradesToConstant guards the removable singularity: the
// exact formula divides by (b1-b0), which is zero when a "ramp" has equal
// endpoints. That must yield the constant-tempo result, not NaN.
func TestEqualTempoRampDegradesToConstant(t *testing.T) {
	t.Parallel()

	m := NewTempoMap([]TempoEvent{
		{Tick: 0, BPM: 120, Curve: CurveStep},
		{Tick: 4 * PPQ, BPM: 120, Curve: CurveLinear},
	})

	got := m.SecondsAt(4 * PPQ)
	require.False(t, math.IsNaN(got), "equal-endpoint ramp must not divide by zero")
	require.InDelta(t, 2.0, got, eps)
}

func TestSamplesRoundTrip(t *testing.T) {
	t.Parallel()

	m := NewTempoMap([]TempoEvent{{Tick: 0, BPM: 120, Curve: CurveStep}})

	require.Equal(t, int64(24000), m.SamplesAt(PPQ, 48000))
	require.Equal(t, int64(96000), m.SamplesAt(4*PPQ, 48000))
	require.InDelta(t, float64(4*PPQ), m.TickAtSample(96000, 48000), 1e-6)
}

func TestTicksBeforeFirstEventUseFirstTempo(t *testing.T) {
	t.Parallel()

	// A tempo map always defines tick 0, but negative or pre-roll positions are
	// legitimate (count-in), and must extrapolate rather than clamp to zero.
	m := NewTempoMap([]TempoEvent{{Tick: 0, BPM: 120, Curve: CurveStep}})
	require.InDelta(t, -0.5, m.SecondsAt(-PPQ), eps)
}

func TestEmptyTempoMapFallsBackToDefault(t *testing.T) {
	t.Parallel()

	// A malformed document should not make the transport divide by zero. The
	// model rejects an empty map, but the engine must still be total.
	m := NewTempoMap(nil)
	require.InDelta(t, 0.5, m.SecondsAt(PPQ), eps)
}

func TestBPMAt(t *testing.T) {
	t.Parallel()

	m := NewTempoMap([]TempoEvent{
		{Tick: 0, BPM: 100, Curve: CurveStep},
		{Tick: 4 * PPQ, BPM: 200, Curve: CurveLinear},
		{Tick: 8 * PPQ, BPM: 50, Curve: CurveStep},
	})

	require.InDelta(t, 100.0, m.BPMAt(0), eps)
	require.InDelta(t, 150.0, m.BPMAt(2*PPQ), eps, "halfway through a linear ramp")
	require.InDelta(t, 200.0, m.BPMAt(4*PPQ), eps)
	require.InDelta(t, 200.0, m.BPMAt(6*PPQ), eps, "step holds until its event")
	require.InDelta(t, 50.0, m.BPMAt(8*PPQ), eps)
	require.InDelta(t, 50.0, m.BPMAt(100*PPQ), eps, "last tempo extends forever")
}

func TestUnsortedEventsAreNormalized(t *testing.T) {
	t.Parallel()

	// The engine must not depend on callers pre-sorting.
	m := NewTempoMap([]TempoEvent{
		{Tick: 4 * PPQ, BPM: 240, Curve: CurveStep},
		{Tick: 0, BPM: 120, Curve: CurveStep},
	})
	require.InDelta(t, 2.0, m.SecondsAt(4*PPQ), eps)
	require.InDelta(t, 2.25, m.SecondsAt(5*PPQ), eps)
}
