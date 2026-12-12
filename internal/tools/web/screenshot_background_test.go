package web

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestScreenshotBackgroundLaunch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX executable stub")
	}
	base := t.TempDir()
	stub := filepath.Join(base, "browser")
	flags := filepath.Join(base, "flags")
	t.Setenv("CHROME_PATH", stub)
	t.Setenv("CAPTURE_FLAGS", flags)
	require.NoError(t, os.WriteFile(stub, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$CAPTURE_FLAGS\"\nexit 1\n"), 0700))
	_, err := capturePageScreenshot(t.Context(), screenshotArgs{URL: "about:blank"}.withDefaults())
	require.Error(t, err)
	b, err := os.ReadFile(flags)
	require.NoError(t, err)
	require.Contains(t, strings.Fields(string(b)), "--headless")
	if runtime.GOOS == "darwin" {
		require.Contains(t, strings.Fields(string(b)), "--enable-gpu")
		require.Contains(t, strings.Fields(string(b)), "--use-angle=metal")
	}
	for _, flag := range []string{"--start-fullscreen", "--kiosk", "--start-maximized", "--disable-popup-blocking"} {
		require.NotContains(t, string(b), flag)
	}
	require.NotContains(t, string(b), base)
	foundProfile := false
	for _, flag := range strings.Split(string(b), "\n") {
		if path, ok := strings.CutPrefix(flag, "--user-data-dir="); ok {
			foundProfile = true
			require.Contains(t, path, "manifold-capture-")
			require.NoDirExists(t, filepath.Dir(path))
		}
	}
	require.True(t, foundProfile)
	require.Equal(t, 25*time.Second, screenshotArgs{WaitSeconds: 10}.timeout())
}

func TestScreenshotRejectsLegacyWait(t *testing.T) {
	for _, value := range []string{"null", "0", "10"} {
		_, err := NewScreenshotTool().Call(t.Context(), []byte(`{"url":"https://example.invalid","foreground_wait_seconds":`+value+"}"))
		require.ErrorContains(t, err, "foreground_wait_seconds")
	}
}
