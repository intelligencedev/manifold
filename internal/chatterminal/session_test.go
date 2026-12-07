//go:build !windows

package chatterminal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestInteractiveShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	s, err := Start(dir, 80, 24)
	require.NoError(t, err)
	t.Cleanup(s.Close)
	require.NoError(t, s.Resize(91, 30))
	require.Error(t, s.Resize(-1, 30))
	require.NoError(t, s.Write("stty size > dimensions; printf 'work%s' ing\n"))
	var seen strings.Builder
	var cursor int64
	deadline := time.Now().Add(6 * time.Second)
	for !strings.Contains(seen.String(), "working") && time.Now().Before(deadline) {
		part := s.Read(cursor)
		seen.Write(part.Data)
		cursor = part.Next
	}
	require.Contains(t, seen.String(), "working")
	size, err := os.ReadFile(filepath.Join(dir, "dimensions"))
	require.NoError(t, err)
	require.Equal(t, "30 91", strings.TrimSpace(string(size)))
	require.NoError(t, s.Write("exit\n"))
	for time.Now().Before(deadline) {
		part := s.Read(cursor)
		cursor = part.Next
		if part.Done {
			return
		}
	}
	t.Fatal("shell did not exit")
}
