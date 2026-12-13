package browser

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

func TestSafariHealthResponses(t *testing.T) {
	for _, tc := range []struct {
		out  string
		code int
		want string
	}{
		{"ok\n", 0, "native"}, {"ok_pull\n", 0, "pull"},
		{"ok\n", 1, "unavailable"}, {"ok\nok\n", 0, "unavailable"},
		{"extension_enabled group_available\n", 0, "unavailable"},
		{"needs_connection browser_closed\n", 1, "closed"},
		{"needs_connection extension_disabled\n", 1, "disabled"},
		{"needs_connection unpaired_or_wrong_profile\n", 1, "unpaired"},
		{"No reply. Open the paired popup and retry.\n", 1, "timeout"},
		{"unknown private data", 1, "unavailable"},
	} {
		var err error
		if tc.code != 0 {
			err = errors.New("unsuccessful exit")
		}
		require.Equal(t, tc.want, probeResult(tc.out, tc.code, err))
	}
	require.Equal(t, "unavailable", probeResult("ok\n", 0, Invalid))
	var output probeOutput
	_, err := output.Write(make([]byte, 129))
	require.ErrorIs(t, err, Invalid)
}

func TestSafariHealthGates(t *testing.T) {
	var service SafariHealth
	pin := strings.Repeat("a", 40)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	require.Equal(t, "unconfigured", service.check(ctx, "", "bad", nil))
	require.Equal(t, "missing", service.check(ctx, t.TempDir(), pin, signedChallenge))
	result := service.check(ctx, "", pin, func(ctx context.Context, app, pin string) string {
		_, ok := ctx.Deadline()
		require.True(t, ok)
		require.Equal(t, "busy", service.check(ctx, app, pin, nil))
		cancel()
		return "native"
	})
	require.Equal(t, "timeout", result)
	require.Equal(t, "pull", service.check(t.Context(), "", pin, func(context.Context, string, string) string { return "pull" }))
	t.Setenv("MANIFOLD_SAFARI_CDHASH", "")
	if runtime.GOOS == "darwin" {
		require.Equal(t, "unconfigured", service.Check(t.Context()))
	} else {
		require.Equal(t, "unsupported", service.Check(t.Context()))
	}
}

func TestSafariRejectsSubstitutedExecutable(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin only")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "Contents", "MacOS")
	require.NoError(t, os.MkdirAll(bin, 0700))
	exe := filepath.Join(bin, "Companion")
	require.NoError(t, os.Symlink("/usr/bin/true", exe))
	require.Equal(t, "untrusted", signedChallenge(t.Context(), dir, strings.Repeat("a", 40)))
}

// Verify the staged app without invoking Safari or its live profile.
func TestSafariSignedBuild(t *testing.T) {
	app := os.Getenv("MANIFOLD_TEST_SAFARI_APP")
	if app == "" || runtime.GOOS != "darwin" {
		t.Skip("opt-in staged bundle")
	}
	pin := os.Getenv("MANIFOLD_TEST_SAFARI_PIN")
	require.Regexp(t, "^[a-f0-9]{40}$", pin)
	require.True(t, verifyProbe(t.Context(), app, pin, probeID))
	require.False(t, verifyProbe(t.Context(), app, strings.Repeat("0", 40), probeID))
	if fixture := os.Getenv("MANIFOLD_TEST_BROKER_APP"); fixture != "" {
		fixturePin := os.Getenv("MANIFOLD_TEST_BROKER_PIN")
		require.Regexp(t, "^[a-f0-9]{40}$", fixturePin)
		require.Equal(t, "untrusted", signedChallenge(t.Context(), fixture, fixturePin))
		require.Equal(t, "count 3\n", executeProbe(t.Context(), fixture, fixturePin, probeID+".test.broker", "safari_count_tabs "+strings.Repeat("b", 64)+" 1"))
		var service SafariHealth
		require.Equal(t, "native", service.check(t.Context(), fixture, fixturePin, func(ctx context.Context, path, pin string) string {
			return runProbe(ctx, path, pin, probeID+".test.broker")
		}))
	}
}
