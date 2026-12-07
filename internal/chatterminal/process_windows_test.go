package chatterminal

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWindowsInteractiveShell(t *testing.T) {
	dir := t.TempDir()
	s, err := Start(dir, 80, 24)
	require.NoError(t, err)
	t.Cleanup(s.Close)
	require.NoError(t, s.Resize(100, 30))
	require.NoError(t, s.Write("echo terminal > terminal-test.txt\r"))
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(filepath.Join(dir, "terminal-test.txt"))
		return err == nil && len(data) > 0
	}, 10*time.Second, 50*time.Millisecond)
}
