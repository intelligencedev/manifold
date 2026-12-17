package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// relaunchScript waits for the quitting app ($1) to exit, at most about two
// minutes, then opens the target ($3) with the given opener ($2). The paths
// arrive as arguments, so they are never parsed as shell code.
const relaunchScript = `i=0; while kill -0 "$1" 2>/dev/null; do i=$((i+1)); [ "$i" -gt 600 ] && exit 1; sleep 0.2; done; exec "$2" "$3"`

var errRelaunchUnavailable = errors.New("restart is not available here; quit and reopen Manifold")

// Relaunch lets Settings apply restart-only changes without a manual quit and
// reopen. It quits through the normal path, so running work drains as usual,
// and a detached helper reopens the app once this process has exited.
type Relaunch struct {
	goos       string
	pid        int
	executable func() (string, error)
	start      func(name string, args ...string) error
	quit       func()
}

// NewRelaunch binds restart to the running app.
func NewRelaunch(app *application.App) *Relaunch {
	return &Relaunch{
		goos:       runtime.GOOS,
		pid:        os.Getpid(),
		executable: os.Executable,
		start:      startDetached,
		quit: func() {
			if app != nil {
				app.Quit()
			}
		},
	}
}

// Available reports whether Restart can reopen the app on this platform.
func (r *Relaunch) Available() bool {
	return r.goos == "darwin"
}

// Restart quits Manifold and reopens the same app once it has exited.
func (r *Relaunch) Restart() error {
	if !r.Available() {
		return errRelaunchUnavailable
	}
	exe, err := r.executable()
	if err != nil {
		return errRelaunchUnavailable
	}
	opener, target := relaunchTarget(exe)
	if err := r.start("/bin/sh", "-c", relaunchScript, "manifold-relaunch", strconv.Itoa(r.pid), opener, target); err != nil {
		return errRelaunchUnavailable
	}
	r.quit()
	return nil
}

// relaunchTarget reopens the .app bundle through Launch Services when the
// executable lives in one, and runs the executable itself otherwise (a
// development build started outside a bundle).
func relaunchTarget(exe string) (opener, target string) {
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	macOS := filepath.Dir(exe)
	contents := filepath.Dir(macOS)
	bundle := filepath.Dir(contents)
	if filepath.Base(macOS) == "MacOS" && filepath.Base(contents) == "Contents" && strings.HasSuffix(bundle, ".app") {
		return "/usr/bin/open", bundle
	}
	return "/usr/bin/env", exe
}
