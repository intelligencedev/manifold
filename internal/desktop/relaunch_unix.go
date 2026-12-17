//go:build !windows

package desktop

import (
	"os/exec"
	"syscall"
)

// startDetached starts a helper in its own process group, so it outlives the
// app that started it.
func startDetached(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
