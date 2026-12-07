//go:build !windows

package chatterminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

type nativeShell struct {
	*os.File
	cmd    *exec.Cmd
	exited atomic.Bool
}

func startShell(dir string, cols, rows int) (process, string, error) {
	shell := os.Getenv("SHELL")
	if !filepath.IsAbs(shell) {
		shell = "/bin/sh"
		if runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		}
	}
	cmd := exec.Command(shell, "-i")
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "TERM=xterm-256color")
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, "", err
	}
	return &nativeShell{File: tty, cmd: cmd}, shell, nil
}
func (s *nativeShell) resize(cols, rows int) error {
	return pty.Setsize(s.File, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}
func (s *nativeShell) wait() { _ = s.cmd.Wait(); s.exited.Store(true) }
func (s *nativeShell) Close() error {
	if s.exited.Load() {
		return s.File.Close()
	}
	// Interactive shells place the foreground job in its own process group.
	if group, err := unix.IoctlGetInt(int(s.Fd()), unix.TIOCGPGRP); err == nil && group > 0 {
		_ = syscall.Kill(-group, syscall.SIGHUP)
	}
	_ = s.cmd.Process.Signal(syscall.SIGHUP)
	// A shell can trap SIGHUP. End must also release such a shell.
	_ = s.cmd.Process.Kill()
	return s.File.Close()
}
