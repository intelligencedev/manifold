package agentd

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync"

	"github.com/rs/zerolog/log"
)

// idleSleepGuard holds a macOS idle-sleep assertion while chat runs execute.
// It prevents only the idle timer: closing the lid, choosing Sleep and a low
// battery still put the computer to sleep, and the worker pauses for those.
// The assertion belongs to a caffeinate child that exits with this process,
// so a crash cannot leave the computer awake.
type idleSleepGuard struct {
	mu      sync.Mutex
	active  map[string]struct{}
	holding func() (release func(), err error)
	release func()
}

// newIdleSleepGuard returns nil when the option is off or unsupported; every
// method is safe on nil.
func newIdleSleepGuard(enabled bool) *idleSleepGuard {
	if !enabled || runtime.GOOS != "darwin" {
		return nil
	}
	return &idleSleepGuard{active: map[string]struct{}{}, holding: holdIdleSleepAssertion}
}

func holdIdleSleepAssertion() (func(), error) {
	cmd := exec.Command("/usr/bin/caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}, nil
}

// track records whether run is executing and holds the assertion while any is.
func (g *idleSleepGuard) track(run string, executing bool) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if executing {
		g.active[run] = struct{}{}
	} else {
		delete(g.active, run)
	}
	switch {
	case len(g.active) > 0 && g.release == nil:
		release, err := g.holding()
		if err != nil {
			log.Warn().Err(err).Msg("idle_sleep_assertion_failed")
			return
		}
		g.release = release
	case len(g.active) == 0 && g.release != nil:
		g.release()
		g.release = nil
	}
}

// close drops the assertion at shutdown.
func (g *idleSleepGuard) close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active = map[string]struct{}{}
	if g.release != nil {
		g.release()
		g.release = nil
	}
}
