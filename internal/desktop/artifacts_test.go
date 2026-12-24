package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestArtifactExportSuccessAndNoOverwrite(t *testing.T) {
	t.Parallel()
	exporter := NewArtifactExports(nil)
	dir := t.TempDir()

	cases := []struct {
		name    string
		content string
	}{
		{"pomodoro-timer.html", "<!doctype html><h1>Pomodoro</h1>"},
		{"diagram.svg", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"></svg>`},
		{"diagram.mmd", "flowchart LR\n  A --> B\n"},
	}

	for _, tc := range cases {
		dest := filepath.Join(dir, tc.name)
		exporter.choose = func(suggested string) (string, error) {
			require.Equal(t, tc.name, suggested)
			return dest, nil
		}

		ok, err := exporter.Save(t.Context(), tc.name, tc.content)
		require.NoError(t, err)
		require.True(t, ok)

		got, err := os.ReadFile(dest)
		require.NoError(t, err)
		require.Equal(t, tc.content, string(got))

		if runtime.GOOS != "windows" {
			st, err := os.Stat(dest)
			require.NoError(t, err)
			require.Zero(t, st.Mode().Perm()&0o077)
		}

		// Attempting to save again to the same path must not overwrite the existing file.
		ok, err = exporter.Save(t.Context(), tc.name, tc.content+" modified")
		require.ErrorIs(t, err, errArtifactExport)
		require.False(t, ok)

		gotAfter, err := os.ReadFile(dest)
		require.NoError(t, err)
		require.Equal(t, tc.content, string(gotAfter))
	}
}

func TestArtifactExportCancelAndFailures(t *testing.T) {
	t.Parallel()
	exporter := NewArtifactExports(nil)

	for _, badName := range []string{
		"../escape.html",
		"sub/file.html",
		"bad..name.html",
		".hidden.html",
		"script.sh",
		"report.txt",
		"",
	} {
		ok, err := exporter.Save(t.Context(), badName, "<div>x</div>")
		require.Error(t, err, "expected error for filename %q", badName)
		require.False(t, ok)
	}

	// Oversize content is rejected before opening the dialog.
	ok, err := exporter.Save(t.Context(), "big.html", strings.Repeat("a", maxArtifactExportBytes+1))
	require.Error(t, err)
	require.False(t, ok)

	// User cancels the native save dialog.
	exporter.choose = func(string) (string, error) { return "", nil }
	ok, err = exporter.Save(t.Context(), "pomodoro.html", "<h1>Hi</h1>")
	require.NoError(t, err)
	require.False(t, ok)

	// Native save dialog fails.
	exporter.choose = func(string) (string, error) { return "", errors.New("dialog failed") }
	ok, err = exporter.Save(t.Context(), "pomodoro.html", "<h1>Hi</h1>")
	require.ErrorIs(t, err, errArtifactExport)
	require.False(t, ok)

	// Mismatched chosen extension is rejected.
	exporter.choose = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "pomodoro.sh"), nil
	}
	ok, err = exporter.Save(t.Context(), "pomodoro.html", "<h1>Hi</h1>")
	require.ErrorIs(t, err, errArtifactExport)
	require.False(t, ok)

	// Cancelled context never creates the file.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dest := filepath.Join(t.TempDir(), "cancelled.html")
	exporter.choose = func(string) (string, error) {
		cancel()
		return dest, nil
	}
	ok, err = exporter.Save(ctx, "cancelled.html", "<h1>Hi</h1>")
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, ok)
	require.NoFileExists(t, dest)
}
