// Package signalstest holds what tests of signal producers need: a recorder
// that keeps events in memory and checks them against the contract, and a
// helper that lists what a package depends on. Like the contract it tests, it
// imports the standard library and internal/signals only.
package signalstest

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"manifold/internal/signals"
)

// Recorder keeps every recorded event in memory. It is safe for concurrent
// use.
type Recorder struct {
	now func() time.Time

	mu      sync.Mutex
	entries []signals.Entry
}

// New returns a recorder for one test. now supplies the time of each entry;
// nil means time.Now. When the test ends, every entry that breaks the
// contract is reported as a test error, so a producer test also proves that
// the producer records valid events.
func New(tb testing.TB, now func() time.Time) *Recorder {
	tb.Helper()
	if now == nil {
		now = time.Now
	}
	r := &Recorder{now: now}
	tb.Cleanup(func() {
		for _, e := range r.Entries() {
			if err := signals.Validate(e); err != nil {
				tb.Errorf("recorded event breaks the contract: %v", err)
			}
		}
	})
	return r
}

// Record implements signals.Recorder.
func (r *Recorder) Record(ctx context.Context, e signals.Event) {
	entry := signals.NewEntry(ctx, r.now(), e)
	r.mu.Lock()
	r.entries = append(r.entries, entry)
	r.mu.Unlock()
}

// Entries returns a copy of what was recorded, in order.
func (r *Recorder) Entries() []signals.Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.entries)
}

// Names returns the name of each recorded event, in order.
func (r *Recorder) Names() []signals.Name {
	entries := r.Entries()
	names := make([]signals.Name, len(entries))
	for i, e := range entries {
		names[i] = e.Event.Name()
	}
	return names
}

// Of returns the recorded events of type E, in order.
func Of[E signals.Event](r *Recorder) []E {
	var out []E
	for _, e := range r.Entries() {
		if event, ok := e.Event.(E); ok {
			out = append(out, event)
		}
	}
	return out
}
