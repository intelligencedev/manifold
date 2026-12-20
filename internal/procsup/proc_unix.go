//go:build unix

package procsup

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

type platform struct{}

func prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func attach(*exec.Cmd) (platform, error) { return platform{}, nil }

func (platform) terminate(pid int) { _ = syscall.Kill(-pid, syscall.SIGTERM) }
func (platform) kill(pid int)      { _ = syscall.Kill(-pid, syscall.SIGKILL) }
func (platform) close()            {}

// reapTree kills the process group a crashed earlier boot left behind.
func reapTree(pid int) error {
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(-pid, 0); errors.Is(err, syscall.ESRCH) {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}
