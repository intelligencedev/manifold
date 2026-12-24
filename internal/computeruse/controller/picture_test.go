package controller

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	cu "manifold/internal/computeruse"

	"github.com/stretchr/testify/require"
)

// The real capture would put a system question on the developer's screen.
func TestPictureIsRecordedOnlyWhenItArrives(t *testing.T) {
	d := testDesktop(t, filepath.Join(t.TempDir(), "test.db"))
	d.grace = 0
	none := func() []uint32 { return []uint32{1} }
	took := func(context.Context) error { return nil }
	require.ErrorIs(t, d.TestPicture(t.Context()), errDesktop, "the stop keys have to work first")
	require.False(t, d.Ready())
	d.EnableStop()
	require.True(t, d.Ready())

	refused := errors.New("refused")
	require.ErrorIs(t, d.testPicture(t.Context(), func(context.Context) error { return refused }, none), refused)
	require.False(t, d.setup.Picture())

	require.NoError(t, d.testPicture(t.Context(), func(ctx context.Context) error {
		require.ErrorIs(t, d.testPicture(ctx, took, none), errDesktop, "one at a time")
		return nil
	}, none))
	require.True(t, d.setup.Picture())

	require.ErrorIs(t, d.testPicture(t.Context(), func(ctx context.Context) error {
		d.Stop()
		return ctx.Err()
	}, none), context.Canceled, "the stop keys end the test too")

	d.current = &operation{ctx: t.Context(), cancel: func() {}}
	require.ErrorIs(t, d.testPicture(t.Context(), took, none), errDesktop, "a task has the screen")
	d.current = nil
}

func TestRunnerReportsAMissingPicture(t *testing.T) {
	srv := scriptModelServer(t, []string{actionJSON(`{"action":"press_key","key":"return"}`), actionJSON(`{"action":"done","summary":"opened"}`)})
	d, o := newTestRunnerOp(t, srv.URL, true)
	d.current = o
	ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{Title: "Safari", PictureProblem: cu.PictureConsent}}}
	status, summary, verified := d.runDriverLoop(o, ds, func(uint64) error { return nil }, 1)
	require.Equal(t, unconfirmed, status)
	require.Equal(t, "opened", summary)
	require.False(t, verified, "nobody saw it")
	require.Equal(t, cu.PictureConsent, o.blind)
	require.Equal(t, cu.PictureConsent, d.view.PictureProblem)
	require.Zero(t, o.images)
	require.Contains(t, formatObservation(ds.snaps[0], "goal", false, 1, nil, ""), "No screenshot arrived")

	d.current = nil
	d.view.Chat = "chat"
	require.Equal(t, cu.PictureConsent, d.Status(t.Context(), "chat").PictureProblem)
	require.Empty(t, d.Status(t.Context(), "other").PictureProblem)
}

func TestStatusNamesABlockedAppOnlyInItsChat(t *testing.T) {
	d := testDesktop(t, filepath.Join(t.TempDir(), "test.db"))
	d.view = Status{Enabled: true, Chat: "chat", Phase: needsPermission, Bundle: "not a bundle"}
	require.Equal(t, len(cu.ReadAccess().Missing()) == 0, d.Status(t.Context(), "chat").AppBlocked)
	require.False(t, d.Status(t.Context(), "other").AppBlocked)
}

// macOS hands over the first picture and only then asks.
func TestPictureCountsOnlyAfterTheAnswer(t *testing.T) {
	for _, c := range []struct {
		name     string
		again    bool // The system asks after every capture.
		stop     bool // The user presses the stop keys while it asks.
		pictures int
		want     error
	}{
		{name: "allowed", pictures: 2},
		{name: "refused", again: true, pictures: 2, want: ErrPictureRefused},
		{name: "stopped", stop: true, pictures: 1, want: context.Canceled},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := testDesktop(t, filepath.Join(t.TempDir(), "test.db"))
			d.EnableStop()
			d.grace = 200 * time.Millisecond
			require.NoError(t, d.setup.MarkPicture(), "an older test does not hide a refusal")
			pictures, looks := 0, 0
			take := func(context.Context) error { pictures++; looks = 0; return nil }
			alerts := func() []uint32 {
				looks++
				if pictures == 0 || (pictures == 2 && !c.again) || looks < 2 || (looks > 4 && !c.stop) {
					return []uint32{7}
				}
				if c.stop && looks == 4 {
					go d.Stop()
				}
				return []uint32{7, 8}
			}
			require.ErrorIs(t, d.testPicture(t.Context(), take, alerts), c.want)
			require.Equal(t, c.pictures, pictures)
			require.Equal(t, c.want == nil, d.setup.Picture())
		})
	}
}
