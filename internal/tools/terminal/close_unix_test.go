//go:build !windows

package terminal

import (
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"manifold/internal/config"

	"github.com/stretchr/testify/require"
)

func TestCloseJoinsSessionCleanup(t *testing.T) {
	requireCommand(t, "cat")
	manager := NewManager(managerTestConfig(config.ExecConfig{}, "cat"), t.TempDir())
	entered := make(chan struct{})
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	manager.mu.Lock()
	s, err := manager.startSessionLocked(preparedStart{
		execCommand: "cat", base: t.TempDir(), rows: 24, cols: 80, timeout: time.Minute,
		cleanup: func() { close(entered); <-gate },
	}, StartRequest{}, time.Now())
	if err == nil {
		manager.sessions[s.id] = s
	}
	manager.mu.Unlock()
	require.NoError(t, err)
	done := make(chan error, 2)
	go func() { done <- manager.Close() }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("cleanup never started")
	}
	go func() { done <- manager.Close() }()
	select {
	case <-done:
		t.Fatal("Close returned before session cleanup finished")
	case <-time.After(30 * time.Millisecond):
	}
	release()
	for range 2 {
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(3 * time.Second):
			t.Fatal("Close blocked after cleanup")
		}
	}
	select {
	case <-s.done:
	default:
		t.Fatal("waiter survived Close")
	}
	require.False(t, s.isRunning())
}

func TestInheritedTerminalDoesNotHoldReader(t *testing.T) {
	requireCommand(t, "echo")
	cmd := exec.CommandContext(t.Context(), "echo", "done")
	master, slave, err := startProcessPTY(cmd, 24, 80)
	require.NoError(t, err)
	defer master.Close()
	defer slave.Close()
	held, err := os.OpenFile(slave.Name(), os.O_RDWR, 0)
	require.NoError(t, err)
	defer held.Close()
	s := &session{cmd: cmd, pty: master, buffer: newOutputBuffer(64), done: make(chan struct{})}
	m := &Manager{}
	m.watchSession(s, slave, time.Minute)
	select {
	case <-s.done:
		snap, info := s.snapshot(0, 64)
		require.False(t, info.Running)
		require.Contains(t, snap.Output, "done")
	case <-time.After(2 * time.Second):
		t.Fatal("PTY remained open after bounded drain")
	}
}

func TestTerminalReaderCanBeInterrupted(t *testing.T) {
	requireCommand(t, "cat")
	cmd := exec.CommandContext(t.Context(), "cat")
	master, slave, err := startProcessPTY(cmd, 24, 80)
	require.NoError(t, err)
	defer func() { _ = cmd.Process.Kill(); _ = slave.Close(); _ = cmd.Wait(); _ = master.Close() }()
	require.NoError(t, master.SetReadDeadline(time.Now()))
	_, err = master.Read(make([]byte, 1))
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)
}
