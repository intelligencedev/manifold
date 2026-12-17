package profile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const localDirectory = "local-profile-v1"
const versionFile = "profile-version"

// The native host owns a single profile for its entire lifetime. A recovery
// selection takes effect on the next launch, never during an active session.
type selection struct {
	locations Locations
	lock      *Lock
	path      string
	isolated  bool
}

var desktop atomic.Pointer[selection]

// Directory returns the selected app directory or the default profile root.
func Directory() (string, error) {
	if s := desktop.Load(); s != nil {
		return s.path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("home directory is unavailable")
	}
	return filepath.Join(home, DirectoryName), nil
}

// DesktopActive reports whether the native host has pinned a profile under
// its launch lock. This includes existing installs in the original directory.
func DesktopActive() bool { return desktop.Load() != nil }

// Isolated reports whether the current desktop is using a fresh profile.
func Isolated() bool {
	s := desktop.Load()
	return s != nil && s.isolated
}

// ActivateDesktop resolves the profile once under the original launch lock.
// Both layouts share that lock so later launches still reach the same host.
func (l *Lock) ActivateDesktop() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.owner == nil {
		return ErrBusy
	}
	root := filepath.Dir(l.dir)
	s := &selection{lock: l, path: root}
	local := filepath.Join(root, localDirectory)
	info, err := os.Lstat(local)
	if err == nil {
		if !info.IsDir() {
			return errors.New("the local profile is not a private directory")
		}
		marker := filepath.Join(local, versionFile)
		info, err = os.Lstat(marker)
		if err != nil || !info.Mode().IsRegular() || info.Size() != 2 {
			return errors.New("cannot verify the local profile version")
		}
		b, err := os.ReadFile(marker)
		if err != nil || string(b) != "1\n" {
			return errors.New("unsupported local profile version")
		}
		s.path = local
		s.isolated = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.New("cannot inspect the local profile")
	}
	s.locations, err = readLocations(s.path)
	if err != nil {
		return err
	}
	if !desktop.CompareAndSwap(nil, s) {
		return ErrBusy
	}
	return nil
}

// CreateLocal selects an empty profile for the next launch. It never copies
// settings, credentials, databases or workspace files from the old profile.
func (l *Lock) CreateLocal() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := desktop.Load()
	if s == nil || s.lock != l || l.owner == nil || s.isolated {
		return ErrBusy
	}
	path := filepath.Join(s.path, localDirectory)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return errors.New("a local profile already exists or cannot be checked")
	}
	pending, err := os.MkdirTemp(s.path, ".new-profile-*")
	if err != nil {
		return err
	}
	marker := filepath.Join(pending, versionFile)
	defer os.Remove(pending)
	defer os.Remove(marker)
	f, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString("1\n")
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(pending, path)
}
