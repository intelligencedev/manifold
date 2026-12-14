package terminal

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestExitWaitsForFinalOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &session{buffer: newOutputBuffer(4)}
		drained := make(chan struct{})
		go s.finish(nil, drained)
		synctest.Wait()
		require.True(t, s.isRunning())
		s.appendOutput([]byte("before"))
		close(drained)
		synctest.Wait()
		snap, info := s.snapshot(0, 4)
		require.False(t, info.Running)
		require.Equal(t, "fore", snap.Output)
		require.True(t, snap.Truncated)
	})
}

func TestExitBoundsAnInheritedPTY(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &session{buffer: newOutputBuffer(32)}
		s.appendOutput([]byte("final"))
		go s.finish(nil, make(chan struct{}))
		synctest.Wait()
		time.Sleep(outputDrainLimit)
		synctest.Wait()
		require.False(t, s.isRunning())
		s.appendOutput([]byte("late"))
		snap, info := s.snapshot(0, 32)
		require.Equal(t, "final", snap.Output)
		require.Equal(t, 0, *info.ExitCode)
	})
}
