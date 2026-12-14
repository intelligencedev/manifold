package rollup

import (
	"slices"
	"time"
)

// Interval is the half-open period [Start, End). An event at End belongs to
// the next interval, so adjacent intervals never count an event twice.
// Events are grouped by their own UTC time; local time and zone are applied
// only where a time is displayed.
type Interval struct {
	Start time.Time
	End   time.Time
}

// Contains reports whether t lies in [Start, End).
func (i Interval) Contains(t time.Time) bool {
	return !t.Before(i.Start) && t.Before(i.End)
}

// IsZero reports whether i is the zero interval, which a [Summary] reads as
// "no limit".
func (i Interval) IsZero() bool { return i.Start.IsZero() && i.End.IsZero() }

// Coverage says for which parts of a window observations exist.
type Coverage struct {
	// Covered are the observed parts of the window, merged and in order.
	Covered []Interval
	// Gaps are the parts with no observation, such as the time the app was
	// closed. Nothing is interpolated across a gap.
	Gaps []Interval
	// Partial is true when the window has at least one gap.
	Partial bool
}

// Cover computes which parts of window the observed intervals cover. An
// observed interval is a period during which the app was recording, for
// example one launch from its first to its last event.
func Cover(window Interval, observed []Interval) Coverage {
	var clipped []Interval
	for _, o := range observed {
		if o.Start.Before(window.Start) {
			o.Start = window.Start
		}
		if o.End.After(window.End) {
			o.End = window.End
		}
		if o.Start.Before(o.End) {
			clipped = append(clipped, o)
		}
	}
	slices.SortFunc(clipped, func(a, b Interval) int { return a.Start.Compare(b.Start) })

	var c Coverage
	cursor := window.Start
	for _, o := range clipped {
		if o.Start.After(cursor) {
			c.Gaps = append(c.Gaps, Interval{Start: cursor, End: o.Start})
		}
		if last := len(c.Covered) - 1; last >= 0 && !o.Start.After(c.Covered[last].End) {
			if o.End.After(c.Covered[last].End) {
				c.Covered[last].End = o.End
			}
		} else {
			c.Covered = append(c.Covered, o)
		}
		if o.End.After(cursor) {
			cursor = o.End
		}
	}
	if cursor.Before(window.End) {
		c.Gaps = append(c.Gaps, Interval{Start: cursor, End: window.End})
	}
	c.Partial = len(c.Gaps) > 0
	return c
}
