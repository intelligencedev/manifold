package chatterminal

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A background job can ignore the hangup and keep the terminal open. macOS
// revokes the terminal when its shell exits. Linux does not, so a Linux
// terminal would need a reader that Close can interrupt.
func TestBackgroundJobDoesNotHoldTerminal(t *testing.T) {
	for _, how := range []string{"exit", "close"} {
		t.Run(how, func(t *testing.T) {
			t.Setenv("SHELL", "/bin/sh")
			s, err := Start(t.TempDir(), 80, 24)
			require.NoError(t, err)
			t.Cleanup(s.Close)
			require.NoError(t, s.Write("(trap '' HUP; exec sleep 8) & printf 'run%s' ning\n"))
			var seen strings.Builder
			var cursor int64
			for deadline := time.Now().Add(5 * time.Second); !strings.Contains(seen.String(), "running"); {
				require.True(t, time.Now().Before(deadline), "shell never started")
				part := s.Read(cursor)
				seen.Write(part.Data)
				cursor = part.Next
			}
			if how == "exit" {
				require.NoError(t, s.Write("exit\n"))
			} else {
				s.Close()
			}
			select {
			case <-s.drained:
			case <-time.After(3 * time.Second):
				t.Fatal("a background job held the terminal reader")
			}
		})
	}
}
