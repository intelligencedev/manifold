package browser

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

// SafariHealth checks the current local pairing. Results are snapshots, never
// leases, action capabilities, or authorization for a later request.
type SafariHealth struct{ busy atomic.Bool }

// Check runs one signed companion challenge without opening a browser.
func (s *SafariHealth) Check(ctx context.Context) string {
	return s.invoke(ctx, signedChallenge)
}
func (s *SafariHealth) invoke(ctx context.Context, challenge func(context.Context, string, string) string) string {
	if runtime.GOOS != "darwin" {
		return "unsupported"
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "missing"
	}
	return s.check(ctx, filepath.Join(home, "Applications", "ManifoldProbe.app"), os.Getenv("MANIFOLD_SAFARI_CDHASH"), challenge)
}

func (s *SafariHealth) check(ctx context.Context, app, pin string, challenge func(context.Context, string, string) string) string {
	if b, err := hex.DecodeString(pin); err != nil || len(b) != 20 {
		return "unconfigured"
	}
	if !s.busy.CompareAndSwap(false, true) {
		return "busy"
	}
	defer s.busy.Store(false)
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	result := challenge(ctx, app, pin)
	if ctx.Err() != nil {
		return "timeout"
	}
	return result
}

const probeID = "dev.manifold.browserprobe"

func signedChallenge(ctx context.Context, app, pin string) string {
	return runProbe(ctx, app, pin, probeID)
}

func runProbe(ctx context.Context, app, pin, identifier string) string {
	return executeProbe(ctx, app, pin, identifier, "")
}
func executeProbe(ctx context.Context, app, pin, identifier, line string) string {
	executable := filepath.Join(app, "Contents", "MacOS", "Companion")
	real, err := filepath.EvalSymlinks(executable)
	if errors.Is(err, os.ErrNotExist) {
		return "missing"
	}
	if err != nil || real != executable {
		return "untrusted"
	}
	f, err := os.Open(executable)
	if err != nil {
		return "untrusted"
	}
	defer f.Close()
	original, err := f.Stat()
	if err != nil || !original.Mode().IsRegular() {
		return "untrusted"
	}
	verify := func() bool {
		current, err := os.Stat(executable)
		return err == nil && os.SameFile(original, current) && verifyProbe(ctx, app, pin, identifier)
	}
	if !verify() {
		return "untrusted"
	}
	// The companion generates a fresh request ID and checks the binding generation
	// at acknowledgement. Only this child's pipe can supply the response.
	mode := "--test-pairing"
	if line != "" {
		mode = "--session"
	}
	cmd := exec.CommandContext(ctx, executable, mode)
	if line != "" {
		cmd.Stdin = strings.NewReader(line + "\n")
	}
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.WaitDelay = 250 * time.Millisecond
	var out probeOutput
	cmd.Stdout = &out
	err = cmd.Run()
	if !verify() {
		return "untrusted"
	}
	if cmd.ProcessState == nil {
		return "unavailable"
	}
	if line != "" {
		if err != nil || cmd.ProcessState.ExitCode() != 0 {
			return "unavailable"
		}
		return out.String()
	}
	return probeResult(out.String(), cmd.ProcessState.ExitCode(), err)
}

func verifyProbe(ctx context.Context, app, pin, identifier string) bool {
	requirement := "anchor apple generic and identifier \"" + identifier + "\" and cdhash H\"" + pin + "\""
	cmd := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", "--deep", "-R="+requirement, app)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	return cmd.Run() == nil
}

type probeOutput struct{ strings.Builder }

func (o *probeOutput) Write(p []byte) (int, error) {
	if o.Len()+len(p) > 128 {
		return 0, Invalid
	}
	return o.Builder.Write(p)
}

func probeResult(out string, exit int, err error) string {
	if err == nil && exit == 0 {
		switch out {
		case "ok\n":
			return "native"
		case "ok_pull\n":
			return "pull"
		}
	}
	if exit == 1 && err != nil {
		switch out {
		case "needs_connection browser_closed\n":
			return "closed"
		case "needs_connection extension_disabled\n":
			return "disabled"
		case "needs_connection unpaired_or_wrong_profile\n":
			return "unpaired"
		case "No reply. Open the paired popup and retry.\n":
			return "timeout"
		}
	}
	return "unavailable"
}
