package rollup

import (
	"testing"
	"time"
	_ "time/tzdata" // the DST test needs zone data on every platform

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func at(hour, minute int) time.Time {
	return time.Date(2026, 12, 12, hour, minute, 0, 0, time.UTC)
}

func TestIntervalIsHalfOpen(t *testing.T) {
	t.Parallel()

	i := Interval{Start: at(10, 0), End: at(11, 0)}
	assert.True(t, i.Contains(at(10, 0)), "the start belongs to the interval")
	assert.True(t, i.Contains(at(10, 59)))
	assert.False(t, i.Contains(at(11, 0)), "the end belongs to the next interval")
	assert.False(t, i.Contains(at(9, 59)))

	// Adjacent intervals count an event on their boundary exactly once.
	next := Interval{Start: at(11, 0), End: at(12, 0)}
	assert.True(t, next.Contains(at(11, 0)))

	assert.True(t, Interval{}.IsZero())
	assert.False(t, i.IsZero())
}

// An event is grouped by its own instant. Where the local clock jumps, the
// UTC interval still holds every event once: the night clocks go back in New
// York has one local hour twice, and both belong to the same local day.
func TestIntervalAcrossADaylightSavingChange(t *testing.T) {
	t.Parallel()

	newYork, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	day := Interval{
		Start: time.Date(2026, 11, 1, 0, 0, 0, 0, newYork).UTC(),
		End:   time.Date(2026, 11, 2, 0, 0, 0, 0, newYork).UTC(),
	}
	assert.Equal(t, 25*time.Hour, day.End.Sub(day.Start), "the local day is 25 hours long")

	firstOneThirty := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)  // 01:30 EDT
	secondOneThirty := time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC) // 01:30 EST
	assert.Equal(t, firstOneThirty.In(newYork).Format("15:04"), secondOneThirty.In(newYork).Format("15:04"))
	assert.True(t, day.Contains(firstOneThirty))
	assert.True(t, day.Contains(secondOneThirty))
	assert.False(t, day.Contains(day.End))
}

func TestCoverMarksGaps(t *testing.T) {
	t.Parallel()

	window := Interval{Start: at(0, 0), End: at(12, 0)}
	tests := []struct {
		name     string
		observed []Interval
		want     Coverage
	}{
		{
			name: "nothing observed",
			want: Coverage{Gaps: []Interval{window}, Partial: true},
		},
		{
			name:     "fully observed",
			observed: []Interval{{at(0, 0), at(12, 0)}},
			want:     Coverage{Covered: []Interval{window}},
		},
		{
			name:     "observed longer than the window",
			observed: []Interval{{at(0, 0).Add(-time.Hour), at(13, 0)}},
			want:     Coverage{Covered: []Interval{window}},
		},
		{
			name:     "app closed in the middle",
			observed: []Interval{{at(8, 0), at(12, 0)}, {at(0, 0), at(3, 0)}},
			want: Coverage{
				Covered: []Interval{{at(0, 0), at(3, 0)}, {at(8, 0), at(12, 0)}},
				Gaps:    []Interval{{at(3, 0), at(8, 0)}},
				Partial: true,
			},
		},
		{
			name:     "started late, stopped early",
			observed: []Interval{{at(2, 0), at(5, 0)}},
			want: Coverage{
				Covered: []Interval{{at(2, 0), at(5, 0)}},
				Gaps:    []Interval{{at(0, 0), at(2, 0)}, {at(5, 0), at(12, 0)}},
				Partial: true,
			},
		},
		{
			name:     "overlapping and adjacent launches merge",
			observed: []Interval{{at(0, 0), at(4, 0)}, {at(3, 0), at(6, 0)}, {at(6, 0), at(12, 0)}, {at(1, 0), at(2, 0)}},
			want:     Coverage{Covered: []Interval{window}},
		},
		{
			name:     "outside and empty intervals are ignored",
			observed: []Interval{{at(13, 0), at(14, 0)}, {at(5, 0), at(5, 0)}, {at(7, 0), at(6, 0)}},
			want:     Coverage{Gaps: []Interval{window}, Partial: true},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, test.want, Cover(window, test.observed))
		})
	}
}
