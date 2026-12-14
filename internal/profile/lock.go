// Package profile guards the per-user Manifold profile so that only one
// process at a time runs a backend, a scheduler or a writer against it.
package profile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	ownerFile = "desktop.lock"
	readyFile = "desktop-ready.lock"

	claimRetryInterval = 25 * time.Millisecond
)

var (
	// ErrRunning reports that another process owns the profile and can accept
	// an activation request.
	ErrRunning = errors.New("profile is in use by a running Manifold")
	// ErrBusy reports that another process owns the profile but was still
	// starting or quitting when the caller stopped waiting.
	ErrBusy = errors.New("profile is in use by a Manifold that is starting or quitting")

	errHeld = errors.New("lock is held by another process")
)

// Lock is exclusive ownership of a profile. The operating system drops it when
// the process ends for any reason, so a crash never needs cleanup and neither
// file's presence means anything. The files are never deleted: removing a
// locked file would let a later process lock a new file at the same path.
type Lock struct {
	mu    sync.Mutex
	owner *os.File
	ready *os.File
	dir   string
}

// Claim takes ownership of the profile whose lock files live in dir. Creating
// that private directory and the files is all it does before it owns them.
//
// When another process owns the profile, Claim returns ErrRunning as soon as
// that process is ready. Until then it keeps trying, so relaunching during
// shutdown succeeds once the old process is gone. It returns ErrBusy when ctx
// ends first. Any other error means ownership is unknown and the caller must
// not start.
func Claim(ctx context.Context, dir string) (*Lock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create profile lock directory: %w", err)
	}
	ticker := time.NewTicker(claimRetryInterval)
	defer ticker.Stop()
	for {
		owner, err := openLocked(filepath.Join(dir, ownerFile), tryExclusive)
		if err == nil {
			return &Lock{owner: owner, dir: dir}, nil
		}
		if !errors.Is(err, errHeld) {
			return nil, fmt.Errorf("claim profile: %w", err)
		}
		// Probe with a shared lock: it conflicts only with the owner, never
		// with other waiting launches.
		probe, err := openLocked(filepath.Join(dir, readyFile), tryShared)
		if errors.Is(err, errHeld) {
			return nil, ErrRunning
		}
		if err != nil {
			return nil, fmt.Errorf("check profile owner: %w", err)
		}
		if err := unlockAndClose(probe); err != nil {
			return nil, fmt.Errorf("check profile owner: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, ErrBusy
		case <-ticker.C:
		}
	}
}

// MarkReady announces that this process accepts activation requests from later
// launches.
func (l *Lock) MarkReady() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.owner == nil {
		return errors.New("mark profile ready: lock was released")
	}
	if l.ready != nil {
		return nil
	}
	// Waits only for a probe in Claim, which releases its lock immediately.
	ready, err := openLocked(filepath.Join(l.dir, readyFile), waitExclusive)
	if err != nil {
		return fmt.Errorf("mark profile ready: %w", err)
	}
	l.ready = ready
	return nil
}

// MarkClosing withdraws MarkReady. Later launches then wait for Release rather
// than hand over to a process that is going away.
func (l *Lock) MarkClosing() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.markClosing()
}

func (l *Lock) markClosing() error {
	if l.ready == nil {
		return nil
	}
	err := unlockAndClose(l.ready)
	l.ready = nil
	return err
}

// Release gives up ownership. Call it last, after every writer has stopped. It
// is safe to call more than once.
func (l *Lock) Release() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.owner == nil {
		return nil
	}
	if s := desktop.Load(); s != nil && s.lock == l {
		desktop.CompareAndSwap(s, nil)
	}
	readyErr := l.markClosing()
	ownerErr := unlockAndClose(l.owner)
	l.owner = nil
	return errors.Join(readyErr, ownerErr)
}

type lockMode int

const (
	tryExclusive lockMode = iota
	tryShared
	waitExclusive
)

func openLocked(path string, mode lockMode) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(file, mode); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

// unlockAndClose unlocks explicitly: while this process starts another program,
// the child briefly holds a copy of the file, which would keep the lock past
// Close.
func unlockAndClose(file *os.File) error {
	return errors.Join(unlockFile(file), file.Close())
}
