package observability

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLogRotationKeepsFourPrivateFiles(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "manifold.log")
	w := &logOutputs{fallback: io.Discard, limit: 5}
	require.NoError(t, w.open(path))
	defer w.close()
	for i := range 8 {
		w.send([]byte(strconv.Itoa(i) + "---\n"))
	}
	for i := range 4 {
		name := logName(path, i)
		data, err := os.ReadFile(name)
		require.NoError(t, err)
		require.Equal(t, strconv.Itoa(7-i)+"---\n", string(data))
		if runtime.GOOS != "windows" {
			st, err := os.Stat(name)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0600), st.Mode().Perm())
		}
	}
	require.NoFileExists(t, logName(path, 4))
}

func TestRotationFailurePreservesOriginalAndFallsBack(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "manifold.log")
	require.NoError(t, os.WriteFile(path, []byte("old\n"), 0600))
	require.NoError(t, os.Mkdir(logName(path, 1), 0700))
	var fallback bytes.Buffer
	w := &logOutputs{fallback: &fallback, limit: 4}
	require.NoError(t, w.open(path))
	defer w.close()
	w.send([]byte("new\n"))
	require.True(t, w.unavailable)
	require.Contains(t, fallback.String(), "diagnostics.file.failed")
	require.Contains(t, fallback.String(), "new\n")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "old\n", string(data))
}

func TestLogUsageCountsOnlyRetainedRegularFiles(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "manifold.log")
	w := &logOutputs{fallback: io.Discard, limit: 5}
	_, _, ok := w.logUsage()
	require.False(t, ok)
	require.NoError(t, w.open(path))
	defer w.close()
	for range 7 {
		w.send([]byte("1234\n"))
	}
	count, size, ok := w.logUsage()
	require.True(t, ok)
	require.Equal(t, 4, count)
	require.EqualValues(t, 20, size)
	require.NoError(t, os.Rename(path+".2", path+".missing"))
	count, size, ok = w.logUsage()
	require.True(t, ok)
	require.Equal(t, 3, count)
	require.EqualValues(t, 15, size)
	require.NoError(t, os.Mkdir(path+".2", 0700))
	_, _, ok = w.logUsage()
	require.False(t, ok)
}
