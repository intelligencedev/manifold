//go:build !windows

package terminal

import (
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// Force output to queue before the manager schedules its reader. Calling
// Wait first is invalid here because Darwin can block exit on a pending drain.
func TestDelayedTerminalReader(t *testing.T) {
	requireCommand(t, "echo")
	cmd := exec.CommandContext(t.Context(), "echo", "last bytes")
	master, slave, err := startProcessPTY(cmd, 24, 80)
	require.NoError(t, err)
	defer master.Close()
	defer slave.Close()
	poll := []unix.PollFd{{Fd: int32(master.Fd()), Events: unix.POLLIN}}
	ready, err := unix.Poll(poll, 2000)
	require.NoError(t, err)
	require.Equal(t, 1, ready)
	require.NotZero(t, poll[0].Revents&unix.POLLIN)
	s := &session{cmd: cmd, pty: master, buffer: newOutputBuffer(64), done: make(chan struct{})}
	m := &Manager{}
	m.watchSession(s, slave, 3*time.Second)
	select {
	case <-s.done:
		snap, info := s.snapshot(0, 64)
		require.Equal(t, "last bytes\r\n", snap.Output)
		require.False(t, info.Running)
		require.Zero(t, *info.ExitCode)
	case <-time.After(4 * time.Second):
		t.Fatal("terminal did not exit after drain")
	}
}
