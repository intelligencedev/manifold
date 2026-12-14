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
	"golang.org/x/sys/unix"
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
		master, err = pollableMaster(master)
	}
	if err == nil {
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

// The terminal ioctls leave the master blocking, on Darwin from the start and
// on Linux because they go through File.Fd. A deadline can still be set on the
// Linux file, so that says nothing about the mode. Closing a blocking file
// cannot interrupt a Read when a descendant still owns a slave. Register a
// nonblocking descriptor with the Go poller after the last ioctl.
func pollableMaster(master *os.File) (*os.File, error) {
	fd, err := unix.FcntlInt(master.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return master, err
	}
	if err = unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return master, err
	}
	polling := os.NewFile(uintptr(fd), master.Name())
	_ = master.Close()
	return polling, nil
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
