package profile

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// expired returns a context that is already done, so Claim makes one attempt.
func expired(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

func TestClaimFollowsOwnerState(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "run")
	owner, err := Claim(expired(t), dir)
	require.NoError(t, err)

	_, err = Claim(expired(t), dir)
	require.ErrorIs(t, err, ErrBusy, "the owner is still starting")

	require.NoError(t, owner.MarkReady())
	require.NoError(t, owner.MarkReady())
	_, err = Claim(expired(t), dir)
	require.ErrorIs(t, err, ErrRunning)

	require.NoError(t, owner.MarkClosing())
	_, err = Claim(expired(t), dir)
	require.ErrorIs(t, err, ErrBusy, "the owner is draining")

	require.NoError(t, owner.Release())
	require.NoError(t, owner.Release())
	require.Error(t, owner.MarkReady())
	next, err := Claim(expired(t), dir)
	require.NoError(t, err)
	require.NoError(t, next.Release())
}

func TestClaimWaitsForDrainingOwner(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	owner, err := Claim(t.Context(), dir)
	require.NoError(t, err)

	type result struct {
		lock *Lock
		err  error
	}
	claimed := make(chan result, 1)
	go func() {
		lock, err := Claim(t.Context(), dir)
		claimed <- result{lock, err}
	}()
	select {
	case got := <-claimed:
		t.Fatalf("claimed a held profile: %+v", got)
	case <-time.After(4 * claimRetryInterval):
	}
	require.NoError(t, owner.Release())
	got := <-claimed
	require.NoError(t, got.err)
	require.NoError(t, got.lock.Release())
}

// Waiting launches probe the owner at the same time. They must not mistake
// each other for a ready owner.
func TestConcurrentClaimsHaveOneOwner(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const launches = 16
	locks := make([]*Lock, launches)
	errs := make([]error, launches)
	ctx, cancel := context.WithTimeout(t.Context(), 10*claimRetryInterval)
	defer cancel()
	var wg sync.WaitGroup
	for i := range launches {
		wg.Go(func() { locks[i], errs[i] = Claim(ctx, dir) })
	}
	wg.Wait()

	owners := 0
	for i := range launches {
		if errs[i] == nil {
			owners++
			defer func() { assert.NoError(t, locks[i].Release()) }()
			continue
		}
		assert.ErrorIs(t, errs[i], ErrBusy)
	}
	assert.Equal(t, 1, owners)
}

func TestClaimFailsClosed(t *testing.T) {
	t.Parallel()
	blocked := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocked, nil, 0o600))
	_, err := Claim(t.Context(), filepath.Join(blocked, "run"))
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrRunning)
	require.NotErrorIs(t, err, ErrBusy)
}

func TestClaimCreatesPrivateFiles(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not report POSIX permissions")
	}
	dir := filepath.Join(t.TempDir(), "run")
	lock, err := Claim(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, lock.Release()) })
	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	info, err = os.Stat(filepath.Join(dir, ownerFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

// A child holds copies of this process's files between fork and exec.
func TestMarkClosingFreesTheLockWhileProcessesStart(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithCancel(t.Context())
	var starters sync.WaitGroup
	for range 4 {
		starters.Go(func() {
			for ctx.Err() == nil {
				_ = exec.Command(os.Args[0], "-test.run=^$").Run()
			}
		})
	}
	defer starters.Wait()
	defer stop()
	for range 200 {
		dir := t.TempDir()
		lock, err := Claim(t.Context(), dir)
		require.NoError(t, err)
		require.NoError(t, lock.MarkReady())
		require.NoError(t, lock.MarkClosing())
		waitCtx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		_, err = Claim(waitCtx, dir)
		cancel()
		require.ErrorIs(t, err, ErrBusy)
		require.NoError(t, lock.Release())
		next, err := openLocked(filepath.Join(dir, ownerFile), tryExclusive)
		require.NoError(t, err)
		require.NoError(t, next.Close())
	}
}
