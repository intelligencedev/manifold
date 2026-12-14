package rollup

import (
	"errors"
	"math"
	"slices"
	"time"

	"manifold/internal/signals"
)

// Histogram counts observations in buckets with explicit upper bounds, plus
// one overflow bucket. Two histograms with the same bounds merge exactly, so
// a percentile over a long period is computed from merged counts and never
// from the percentiles of its parts.
type Histogram struct {
	// Bounds are the inclusive upper bounds, ascending.
	Bounds []float64
	// Counts has one entry per bound.
	Counts []uint64
	// Overflow counts observations above the last bound.
	Overflow uint64
	// Count is the number of observations and Sum is their total.
	Count uint64
	Sum   float64
}

// NewHistogram returns an empty histogram with the given upper bounds.
func NewHistogram(bounds []float64) *Histogram {
	return &Histogram{Bounds: slices.Clone(bounds), Counts: make([]uint64, len(bounds))}
}

// NewDurationHistogram returns an empty histogram of seconds with the bounds
// every duration in the catalog shares.
func NewDurationHistogram() *Histogram {
	return NewHistogram(signals.DurationBuckets())
}

// Observe adds one observation. Negative and non-finite values are ignored.
func (h *Histogram) Observe(v float64) {
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	h.Count++
	h.Sum += v
	i, _ := slices.BinarySearch(h.Bounds, v)
	if i == len(h.Bounds) {
		h.Overflow++
		return
	}
	h.Counts[i]++
}

// ObserveDuration adds d in seconds.
func (h *Histogram) ObserveDuration(d time.Duration) { h.Observe(d.Seconds()) }

// ErrBounds is returned when two histograms cannot be merged.
var ErrBounds = errors.New("rollup: histograms have different bounds")

// Merge adds the observations of other to h. It changes nothing and returns
// ErrBounds when the bounds differ.
func (h *Histogram) Merge(other *Histogram) error {
	if other == nil {
		return nil
	}
	if !slices.Equal(h.Bounds, other.Bounds) {
		return ErrBounds
	}
	for i, n := range other.Counts {
		h.Counts[i] += n
	}
	h.Overflow += other.Overflow
	h.Count += other.Count
	h.Sum += other.Sum
	return nil
}

// Quantile is an estimate read from a histogram.
type Quantile struct {
	// Value is in the unit of the histogram.
	Value float64
	// Samples is the number of observations it was computed from.
	Samples uint64
	// Approximate is true: the value is interpolated inside one bucket.
	Approximate bool
	// Overflow is true when the quantile lies above the last bound. Value is
	// then that bound, a lower limit.
	Overflow bool
}

// MinSamples is the smallest number of observations from which the q
// quantile is reported: enough for at least one observation to lie above it.
// That is 2 for the median and 20 for p95.
func MinSamples(q float64) uint64 {
	if q <= 0 || q >= 1 {
		return math.MaxUint64
	}
	return uint64(max(1, math.Ceil(1/(1-q)-1e-9)))
}

// Quantile estimates the q quantile, 0 < q < 1. It reports false when the
// histogram holds fewer than [MinSamples] observations: a p95 of fewer than
// twenty samples is not shown.
func (h *Histogram) Quantile(q float64) (Quantile, bool) {
	if h.Count < MinSamples(q) {
		return Quantile{Samples: h.Count}, false
	}
	// The observation of rank ceil(q*n), counting from 1.
	rank := uint64(max(1, math.Ceil(q*float64(h.Count)-1e-9)))
	var seen uint64
	lower := 0.0
	for i, n := range h.Counts {
		if n > 0 && seen+n >= rank {
			within := float64(rank-seen) / float64(n)
			value := lower + (h.Bounds[i]-lower)*within
			return Quantile{Value: value, Samples: h.Count, Approximate: true}, true
		}
		seen += n
		lower = h.Bounds[i]
	}
	return Quantile{Value: lower, Samples: h.Count, Approximate: true, Overflow: true}, true
}
