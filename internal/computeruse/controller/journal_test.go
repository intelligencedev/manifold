package controller

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	cu "manifold/internal/computeruse"

	"github.com/stretchr/testify/require"
)

func effectState(t *testing.T, d *Desktop, o *operation) (state string) {
	t.Helper()
	require.NoError(t, d.db.QueryRow(`SELECT state FROM cu_effects WHERE operation=?`, o.id).Scan(&state))
	return state
}

func allow(uint64) error { return nil }

func TestRunnerRecordsAnActionBeforeSendingIt(t *testing.T) {
	srv := scriptModelServer(t, []string{actionJSON(`{"action":"click","element_token":"s1:1"}`), actionJSON(`{"action":"done"}`)})
	d, o := newTestRunnerOp(t, srv.URL, true)
	during := ""
	ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{PNG: []byte{1}}}, receiptFn: func(a cu.ActionRequest) (cu.ActionReceipt, error) {
		during = effectState(t, d, o)
		return cu.ActionReceipt{Tool: a.Action, Dispatched: true}, nil
	}}
	_, _, verified := d.runDriverLoop(o, ds, allow, 1)
	require.True(t, verified)
	require.Equal(t, effectDispatching, during)
	require.Equal(t, effectDispatched, effectState(t, d, o))
}

func TestRunnerSendsNothingItCannotRecord(t *testing.T) {
	srv := scriptModelServer(t, []string{actionJSON(`{"action":"click","element_token":"s1:1"}`)})
	d, o := newTestRunnerOp(t, srv.URL, true)
	_, err := d.db.Exec(`DROP TABLE cu_effects`)
	require.NoError(t, err)
	ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{PNG: []byte{1}}}}
	status, _, verified := d.runDriverLoop(o, ds, allow, 1)
	require.Equal(t, journalError, status)
	require.False(t, verified)
	require.Empty(t, ds.dispatched)
}

func TestRecoverSettlesActionsOfACrashedLaunch(t *testing.T) {
	for state, want := range map[string]string{effectDispatching: effectUnknown, effectAwaiting: effectCancelled} {
		d, o := newTestRunnerOp(t, "http://127.0.0.1", true)
		f := &effect{nonce: randomID(), action: "click", approval: randomID()}
		require.NoError(t, d.openEffect(o, f, state))
		require.NoError(t, d.recover(t.Context()))
		require.Equal(t, want, effectState(t, d, o))
	}
}

func TestRunnerAsksWhenTheModelMissesTheRisk(t *testing.T) {
	srv := scriptModelServer(t, []string{actionJSON(`{"action":"click","element_token":"s1:1","irreversible":false}`)})
	d, o := newTestRunnerOp(t, srv.URL, false)
	o.decision <- false
	ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{PNG: []byte{1}, Elements: []cu.Element{{Token: "s1:1", Role: "AXButton", Title: "Send"}}}}}
	status, _, _ := d.runDriverLoop(o, ds, allow, 1)
	require.Equal(t, "denied", status)
	require.Empty(t, ds.dispatched)
	require.Equal(t, effectCancelled, effectState(t, d, o))
}

func TestRunnerLooksBeforeItBelievesAnInspectTurn(t *testing.T) {
	done := actionJSON(`{"action":"done","summary":"ok"}`)
	srv := scriptModelServer(t, []string{actionJSON(`{"action":"press_key","key":"return"}`), actionJSON(`{"action":"inspect","query":"total"}`), done, done})
	d, o := newTestRunnerOp(t, srv.URL, true)
	ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{PNG: []byte{1}}, {PNG: []byte{1}}, {}, {PNG: []byte{1}}}}
	status, _, verified := d.runDriverLoop(o, ds, allow, 1)
	require.Equal(t, "verified", status)
	require.True(t, verified)
	require.Equal(t, []bool{true, true, false, true}, ds.screenshots)
}

func TestQuarantineEndsOnlyWhenTheDriverIsGone(t *testing.T) {
	d := testDesktop(t, filepath.Join(t.TempDir(), "test.db"))
	child, err := d.sup.Start(t.Context(), "run", exec.Command("/bin/sleep", "60"))
	require.NoError(t, err)
	g, err := d.gm.MintLocal(cu.MintRequest{UserID: "local", SessionID: "chat", RunID: "run", ApprovedApps: []string{"com.apple.finder"}, Ceiling: cu.EffectReadOnly})
	require.NoError(t, err)
	l, err := d.gm.AcquireLease(g.ID, g.Token)
	require.NoError(t, err)
	d.gm.QuarantineLease(l, "stop_fault")
	d.EnableStop()
	require.False(t, d.Ready(), "still locked")

	d.mu.Lock()
	require.True(t, d.quarantined())
	d.mu.Unlock()
	require.Eventually(t, d.Ready, 5*time.Second, 10*time.Millisecond)
	exited := make(chan struct{})
	go func() { _ = child.Wait(); close(exited) }()
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("unlocked while the driver still ran")
	}
	_, err = d.gm.AcquireLease(g.ID, g.Token)
	require.NoError(t, err)
}
