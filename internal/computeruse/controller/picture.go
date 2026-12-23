package controller

import (
	"context"
	"errors"
	"slices"
	"time"

	cu "manifold/internal/computeruse"
)

const (
	// pictureTimeout bounds one capture.
	pictureTimeout = 30 * time.Second
	// questionTimeout is how long the user has to answer the system.
	questionTimeout = 2 * time.Minute
	// alertGrace is how long after a capture the system may still put up its
	// question. macOS 27.3 took about 70 ms.
	alertGrace = 1500 * time.Millisecond
	alertPoll  = 50 * time.Millisecond
)

// ErrPictureRefused reports that the system kept asking after an answer, so
// direct capture was not allowed.
var ErrPictureRefused = errors.New("the system did not allow direct capture")

// TestPicture has the driver capture the main display once, the way a task
// does, and records that a picture came back. The system may ask the user about
// direct capture now, instead of in the middle of a task. It hands over the
// first picture before it asks, so that one proves nothing: after an answer
// the test takes another, which has to arrive without a question.
func (d *Desktop) TestPicture(ctx context.Context) error {
	return d.testPicture(ctx, d.openPicture, cu.AlertWindows)
}

func (d *Desktop) testPicture(ctx context.Context, take func(context.Context) error, alerts func() []uint32) error {
	d.mu.Lock()
	if !d.view.Ready || d.current != nil || d.endTest != nil || d.closed {
		d.mu.Unlock()
		return errDesktop
	}
	ctx, d.endTest = context.WithTimeout(ctx, questionTimeout+2*pictureTimeout)
	d.wg.Add(1)
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.endTest()
		d.endTest = nil
		if q, _, _ := d.gm.QuarantineStatus(); q {
			d.view.Ready = false
		}
		d.mu.Unlock()
		d.wg.Done()
	}()
	for range 2 {
		before := alerts()
		one, cancel := context.WithTimeout(ctx, pictureTimeout)
		err := take(one)
		cancel()
		asked, waitErr := d.awaitAnswer(ctx, alerts, before)
		if waitErr != nil {
			return errors.Join(waitErr, d.setup.DropPicture())
		}
		if !asked {
			if err != nil {
				return err
			}
			return d.setup.MarkPicture()
		}
	}
	return errors.Join(ErrPictureRefused, d.setup.DropPicture())
}

// awaitAnswer reports whether the system put up a question that was not there
// before, and returns once it is gone.
func (d *Desktop) awaitAnswer(ctx context.Context, alerts func() []uint32, before []uint32) (bool, error) {
	fresh := func() bool {
		return slices.ContainsFunc(alerts(), func(id uint32) bool { return !slices.Contains(before, id) })
	}
	tick := time.NewTicker(alertPoll)
	defer tick.Stop()
	asked := false
	for start := time.Now(); ; {
		open := fresh()
		asked = asked || open
		if !open && (asked || time.Since(start) >= d.grace) {
			return asked, nil
		}
		select {
		case <-ctx.Done():
			// Without a question on screen the capture itself has the reason.
			if asked {
				return true, ctx.Err()
			}
			return false, nil
		case <-tick.C:
		}
	}
}

func (d *Desktop) openPicture(ctx context.Context) error {
	if ax, screen := cu.HostAccess(); !ax || !screen {
		return cu.ErrHostAccess
	}
	// The test controls no app. A grant must name one, and this one reads only.
	g, err := d.gm.MintLocal(cu.MintRequest{
		UserID: "local", SessionID: "setup", RunID: randomID(),
		ApprovedApps: []string{"com.apple.finder"}, Ceiling: cu.EffectReadOnly, TTL: pictureTimeout,
	})
	if err != nil {
		return err
	}
	defer d.gm.Revoke(g.ID)
	l, err := d.gm.AcquireLease(g.ID, g.Token)
	if err != nil {
		return err
	}
	defer d.gm.ReleaseLease(l)
	check := func(epoch uint64) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return d.gm.CheckEpoch(epoch)
	}
	ds, err := cu.OpenDriver(ctx, d.sup, l, check, func(reason string) { d.gm.QuarantineLease(l, reason) }, true)
	if err != nil {
		return err
	}
	defer func() {
		if ds.Stop().State != cu.CancelStopped {
			d.gm.QuarantineLease(l, "stop_fault")
		}
	}()
	return ds.TestPicture(ctx)
}
