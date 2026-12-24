package controller

import (
	"context"
	"testing"
	"time"

	cu "manifold/internal/computeruse"

	"github.com/stretchr/testify/require"
)

const appPID, otherPID = 123, 7

// desk is a pretend screen: which app is in front, and the input so far.
type desk struct {
	front int
	input cu.InputCounts
}

func (d *desk) watch() *takeover {
	return newTakeover(func() int { return d.front }, func() cu.InputCounts { return d.input })
}

func TestInputBeforeTheAppIsBoundIsNotATakeover(t *testing.T) {
	for name, input := range map[string]cu.InputCounts{
		"run click": {Click: 1}, "typed task": {Key: 1}, "scroll": {Scroll: 1}, "none": {},
	} {
		t.Run(name, func(t *testing.T) {
			d := &desk{front: otherPID}
			w := d.watch()
			require.NoError(t, w.check(), "nothing is bound yet")
			d.input = input
			d.front = appPID
			w.bind(t.Context(), appPID, true)
			require.NoError(t, w.check())
			require.NoError(t, w.check(), "it stays quiet")
			want := ""
			if kinds := input.Since(cu.InputCounts{}); kinds != "" {
				want = "binding:" + kinds
			}
			require.Equal(t, want, w.note())
		})
	}
}

// The app can come forward a moment after the driver reports that it did.
func TestBindWaitsForTheRaisedApp(t *testing.T) {
	d := &desk{front: otherPID}
	looks := 0
	w := newTakeover(func() int {
		if looks++; looks == 3 {
			d.front = appPID
			d.input.Click++ // Counted because of the switch.
		}
		return d.front
	}, func() cu.InputCounts { return d.input })
	w.bind(t.Context(), appPID, true)
	require.NoError(t, w.check())
	require.Equal(t, "binding:click", w.note())

	// An app that never comes forward, or is not raised, does not hold it up.
	d = &desk{front: otherPID}
	start := time.Now()
	d.watch().bind(t.Context(), appPID, false)
	require.Less(t, time.Since(start), raiseTimeout)
	d.watch().bind(t.Context(), appPID, true)
	require.Less(t, time.Since(start), 10*raiseTimeout)
}

func TestInputInTheBoundAppIsATakeover(t *testing.T) {
	for kind, input := range map[string]cu.InputCounts{
		"key": {Key: 1}, "click": {Click: 1}, "drag": {Drag: 1}, "scroll": {Scroll: 1},
	} {
		d := &desk{front: appPID}
		w := d.watch()
		w.bind(t.Context(), appPID, true)
		d.input = input
		require.ErrorIs(t, w.check(), cu.ErrTakeover, kind)
		require.Equal(t, "takeover:"+kind, w.note())
	}

	// A click that brings the background app forward is one too.
	d := &desk{front: otherPID}
	w := d.watch()
	w.bind(t.Context(), appPID, false)
	require.NoError(t, w.check())
	d.input.Click++
	require.NoError(t, w.check(), "the user works in another app")
	d.front = appPID
	require.ErrorIs(t, w.check(), cu.ErrTakeover)

	// The app coming forward by itself is not.
	d = &desk{front: otherPID}
	w = d.watch()
	w.bind(t.Context(), appPID, false)
	d.front = appPID
	require.NoError(t, w.check())
}

func TestRunnerStartsAfterARunClickAndStopsForTheUser(t *testing.T) {
	click := actionJSON(`{"action":"click","element_token":"s1:1"}`)
	srv := scriptModelServer(t, []string{click, click})
	d, o := newTestRunnerOp(t, srv.URL, true)
	screen := &desk{front: otherPID}
	w := screen.watch()
	screen.input = cu.InputCounts{Key: 3, Click: 1}
	screen.front = appPID
	w.bind(o.ctx, appPID, true)
	ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{PNG: []byte{1}}}, receiptFn: func(a cu.ActionRequest) (cu.ActionReceipt, error) {
		screen.input.Key++ // The user types during the first step.
		return cu.ActionReceipt{Tool: a.Action, Dispatched: true}, nil
	}}
	status, _, verified := d.runDriverLoop(o, ds, func(uint64) error { return w.check() }, 1)
	require.Equal(t, "paused • user input detected", status)
	require.False(t, verified)
	require.Equal(t, 1, o.step)
	require.Len(t, ds.dispatched, 1, "nothing is sent after the user takes over")

	o.input = w.note()
	require.NoError(t, d.finish(o, status))
	var note string
	require.NoError(t, d.db.QueryRowContext(context.Background(), `SELECT input FROM cu_operations WHERE id=?`, o.id).Scan(&note))
	require.Equal(t, "binding:key+click takeover:key", note)
}
