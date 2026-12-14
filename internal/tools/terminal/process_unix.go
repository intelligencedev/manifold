//go:build !windows

package terminal

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// Return both ends so the manager can start the reader before closing the slave.
// Darwin drops unread output when the last slave closes. Closing it as soon
// as Start returns loses output from programs that exit before the reader runs.
func startProcessPTY(cmd *exec.Cmd, rows, cols int) (*os.File, *os.File, error) {
	master, slave, err := pty.Open()
	if err != nil {
		return nil, nil, err
	}
	if err = pty.Setsize(master, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}); err == nil {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
		err = cmd.Start()
	}
	if err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

func terminateProcess(cmd *exec.Cmd, signalName string, grace time.Duration, done <-chan struct{}) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	sig := parseSignal(signalName)
	pid := cmd.Process.Pid
	if err := syscall.Kill(-pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	if sig == syscall.SIGKILL || grace <= 0 {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-time.After(grace):
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

func parseSignal(signalName string) syscall.Signal {
	switch strings.ToLower(strings.TrimSpace(signalName)) {
	case "kill", "sigkill", "9":
		return syscall.SIGKILL
	case "term", "terminate", "sigterm", "15":
		return syscall.SIGTERM
	default:
		return syscall.SIGINT
	}
}
