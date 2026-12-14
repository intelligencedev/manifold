package rollup

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
)

func TestHistogramCountsIntoInclusiveUpperBounds(t *testing.T) {
	t.Parallel()

	h := NewHistogram([]float64{1, 2, 5})
	for _, v := range []float64{0, 0.5, 1, 1.0001, 2, 4.9, 5, 5.0001, 600} {
		h.Observe(v)
	}

	assert.Equal(t, []uint64{3, 2, 2}, h.Counts)
	assert.Equal(t, uint64(2), h.Overflow)
	assert.Equal(t, uint64(9), h.Count)
	assert.InDelta(t, 619.4002, h.Sum, 1e-9)
}

func TestHistogramIgnoresValuesThatAreNotMeasurements(t *testing.T) {
	t.Parallel()

	h := NewHistogram([]float64{1})
	h.Observe(-0.1)
	h.Observe(math.NaN())
	h.Observe(math.Inf(1))
	h.ObserveDuration(-time.Second)

	assert.Zero(t, h.Count)
	assert.Zero(t, h.Sum)
}

func TestDurationHistogramUsesTheCatalogBuckets(t *testing.T) {
	t.Parallel()

	h := NewDurationHistogram()
	assert.Equal(t, signals.DurationBuckets(), h.Bounds)

	h.ObserveDuration(1500 * time.Millisecond)
	assert.Equal(t, uint64(1), h.Count)
	assert.InDelta(t, 1.5, h.Sum, 1e-9)
}

func TestHistogramMergeAddsBuckets(t *testing.T) {
	t.Parallel()

	a, b := NewHistogram([]float64{1, 2}), NewHistogram([]float64{1, 2})
	a.Observe(0.5)
	a.Observe(3)
	b.Observe(1.5)
	b.Observe(1.5)

	require.NoError(t, a.Merge(b))
	assert.Equal(t, []uint64{1, 2}, a.Counts)
	assert.Equal(t, uint64(1), a.Overflow)
	assert.Equal(t, uint64(4), a.Count)
	assert.InDelta(t, 6.5, a.Sum, 1e-9)
	assert.Equal(t, uint64(2), b.Count, "the argument is not changed")

	require.NoError(t, a.Merge(nil))
	assert.Equal(t, uint64(4), a.Count)
}

func TestHistogramMergeRefusesOtherBounds(t *testing.T) {
	t.Parallel()

	a, b := NewHistogram([]float64{1, 2}), NewHistogram([]float64{1, 3})
	a.Observe(0.5)
	b.Observe(0.5)

	require.ErrorIs(t, a.Merge(b), ErrBounds)
	assert.Equal(t, uint64(1), a.Count, "a refused merge changes nothing")
}

func TestMinSamples(t *testing.T) {
	t.Parallel()

	assert.Equal(t, uint64(2), MinSamples(0.5))
	assert.Equal(t, uint64(10), MinSamples(0.9))
	assert.Equal(t, uint64(20), MinSamples(0.95))
	assert.Equal(t, uint64(100), MinSamples(0.99))
	assert.Equal(t, uint64(math.MaxUint64), MinSamples(0))
	assert.Equal(t, uint64(math.MaxUint64), MinSamples(1))
	assert.Equal(t, uint64(math.MaxUint64), MinSamples(-0.5))
}

// No p95 for fewer than twenty samples. The sample size is still reported so
// the app can say why there is no value.
func TestQuantileNeedsEnoughSamples(t *testing.T) {
	t.Parallel()

	h := NewHistogram([]float64{1, 2, 5})
	for range 19 {
		h.Observe(0.5)
	}
	got, ok := h.Quantile(0.95)
	assert.False(t, ok)
	assert.Equal(t, Quantile{Samples: 19}, got)

	_, ok = h.Quantile(0.5)
	assert.True(t, ok, "the median needs two samples")

	h.Observe(0.5)
	got, ok = h.Quantile(0.95)
	assert.True(t, ok)
	assert.Equal(t, uint64(20), got.Samples)
	assert.True(t, got.Approximate)

	empty := NewHistogram([]float64{1})
	_, ok = empty.Quantile(0.5)
	assert.False(t, ok)
	_, ok = h.Quantile(1)
	assert.False(t, ok)
}

func TestQuantileInterpolatesInsideOneBucket(t *testing.T) {
	t.Parallel()

	h := NewHistogram([]float64{1, 2, 4})
	for range 10 {
		h.Observe(0.5) // bucket (0, 1]
	}
	for range 10 {
		h.Observe(3) // bucket (2, 4]
	}

	median, ok := h.Quantile(0.5)
	require.True(t, ok)
	assert.InDelta(t, 1.0, median.Value, 1e-9, "rank 10 of 20 is the last observation of the first bucket")
	assert.False(t, median.Overflow)

	p95, ok := h.Quantile(0.95)
	require.True(t, ok)
	assert.InDelta(t, 3.8, p95.Value, 1e-9, "rank 19 is the ninth of ten in (2, 4]")
	assert.True(t, p95.Approximate)
}

func TestQuantileAboveTheLastBoundIsALowerLimit(t *testing.T) {
	t.Parallel()

	h := NewHistogram([]float64{1, 2})
	for range 10 {
		h.Observe(0.5)
	}
	for range 10 {
		h.Observe(900)
	}

	got, ok := h.Quantile(0.95)
	require.True(t, ok)
	assert.Equal(t, Quantile{Value: 2, Samples: 20, Approximate: true, Overflow: true}, got)
}

// A percentile over a period comes from the merged counts. Averaging the
// percentiles of the parts gives a different, wrong number.
func TestPercentileIsComputedOverMergedObservations(t *testing.T) {
	t.Parallel()

	quiet, busy := NewDurationHistogram(), NewDurationHistogram()
	for range 20 {
		quiet.ObserveDuration(40 * time.Millisecond)
	}
	for range 180 {
		busy.ObserveDuration(40 * time.Millisecond)
	}
	for range 20 {
		busy.ObserveDuration(25 * time.Second)
	}

	quietP95, ok := quiet.Quantile(0.95)
	require.True(t, ok)
	busyP95, ok := busy.Quantile(0.95)
	require.True(t, ok)

	merged := NewDurationHistogram()
	require.NoError(t, merged.Merge(quiet))
	require.NoError(t, merged.Merge(busy))
	mergedP95, ok := merged.Quantile(0.95)
	require.True(t, ok)

	// 20 of 220 observations are slow, so the true p95 is slow.
	assert.Greater(t, mergedP95.Value, 20.0)
	assert.LessOrEqual(t, mergedP95.Value, 30.0)
	average := (quietP95.Value + busyP95.Value) / 2
	assert.Greater(t, math.Abs(mergedP95.Value-average), 5.0)
	assert.Equal(t, uint64(220), mergedP95.Samples)

	// Merging is exact: the same observations in one histogram give the same
	// answer.
	whole := NewDurationHistogram()
	for range 200 {
		whole.ObserveDuration(40 * time.Millisecond)
	}
	for range 20 {
		whole.ObserveDuration(25 * time.Second)
	}
	assert.Equal(t, whole.Counts, merged.Counts)
	wholeP95, _ := whole.Quantile(0.95)
	assert.Equal(t, wholeP95, mergedP95)
}
