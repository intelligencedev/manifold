package sandbox

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

type wrongTypeKey struct{}

func TestStringScopeValues(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		with func(context.Context, string) context.Context
		from func(context.Context) (string, bool)
	}{
		{"session", WithSessionID, SessionIDFromContext},
		{"project", WithProjectID, ProjectIDFromContext},
		{"objective", WithObjectiveID, ObjectiveIDFromContext},
		{"room", WithRoomID, RoomIDFromContext},
		{"route", WithRouteTarget, RouteTargetFromContext},
		{"base dir", WithBaseDir, BaseDirFromContext},
		{"auth cookie", WithAuthCookie, AuthCookieFromContext},
	}
	for _, tc := range tests {
		got, ok := tc.from(tc.with(t.Context(), "value-1"))
		assert.True(t, ok, tc.name)
		assert.Equal(t, "value-1", got, tc.name)

		// An empty value reads as absent, so callers fall back to defaults.
		_, ok = tc.from(tc.with(t.Context(), ""))
		assert.False(t, ok, tc.name+" empty")

		// A nil parent is tolerated on write and read (documented contract).
		got, ok = tc.from(tc.with(nil, "value-2")) //nolint:staticcheck
		assert.True(t, ok, tc.name+" nil parent")
		assert.Equal(t, "value-2", got)
		_, ok = tc.from(nil) //nolint:staticcheck
		assert.False(t, ok, tc.name+" nil ctx")

		// The innermost value wins.
		got, _ = tc.from(tc.with(tc.with(t.Context(), "outer"), "inner"))
		assert.Equal(t, "inner", got, tc.name)
		_, ok = tc.from(context.WithValue(t.Context(), wrongTypeKey{}, "x"))
		assert.False(t, ok, tc.name+" unrelated key")
	}
}

func TestUserIDFromContext(t *testing.T) {
	t.Parallel()
	_, ok := UserIDFromContext(t.Context())
	assert.False(t, ok)
	_, ok = UserIDFromContext(nil) //nolint:staticcheck
	assert.False(t, ok)
	id, ok := UserIDFromContext(WithUserID(t.Context(), 0))
	assert.True(t, ok, "the system user 0 is a real value")
	assert.Zero(t, id)
	id, ok = UserIDFromContext(WithUserID(nil, 42)) //nolint:staticcheck
	assert.True(t, ok)
	assert.Equal(t, int64(42), id)
}

func TestAuthorizedRootAlsoSetsBaseDir(t *testing.T) {
	t.Parallel()
	ctx := WithAuthorizedRoot(t.Context(), "/projects/a")
	root, ok := AuthorizedRootFromContext(ctx)
	require.True(t, ok)
	assert.Equal(t, "/projects/a", root)
	assert.Equal(t, "/projects/a", ResolveBaseDir(ctx, "/default"))

	// A plain base dir never grants authority outside the configured roots.
	plain := WithBaseDir(t.Context(), "/projects/b")
	_, ok = AuthorizedRootFromContext(plain)
	assert.False(t, ok)
	assert.Equal(t, "/projects/b", ResolveBaseDir(plain, "/default"))

	// A later base dir narrows the working folder but keeps the authorized root.
	nested := WithBaseDir(ctx, "/projects/a/sub")
	root, _ = AuthorizedRootFromContext(nested)
	assert.Equal(t, "/projects/a", root)
	assert.Equal(t, "/projects/a/sub", ResolveBaseDir(nested, "/default"))

	assert.Equal(t, "/default", ResolveBaseDir(t.Context(), "/default"))
	_, ok = AuthorizedRootFromContext(WithAuthorizedRoot(t.Context(), ""))
	assert.False(t, ok)
	_, ok = AuthorizedRootFromContext(nil) //nolint:staticcheck
	assert.False(t, ok)
}

// The schema hints follow the launch mode, which is process-wide and set once,
// so each mode runs in its own test process.
func TestSchemaHintsFollowLaunchMode(t *testing.T) {
	if raw := os.Getenv("MANIFOLD_TEST_HINT_MODE"); raw != "" {
		if raw != "unset" {
			require.NoError(t, SetProcessSandboxMode(config.SandboxMode(raw)))
		}
		confined := raw != string(config.SandboxModeOff)
		assert.Equal(t, confined, SchemaPathHint() == "Path relative to the project root. Absolute paths and paths outside the project are rejected.")
		assert.Equal(t, confined, SchemaCommandHint() == "Path-like command arguments must stay inside the project workspace.")
		assert.NotEmpty(t, SchemaPathHint())
		assert.NotEmpty(t, SchemaCommandHint())
		return
	}
	for _, mode := range []string{"unset", string(config.SandboxModeEnforced), string(config.SandboxModePermissive), string(config.SandboxModeOff)} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSchemaHintsFollowLaunchMode$")
		cmd.Env = append(os.Environ(), "MANIFOLD_TEST_HINT_MODE="+mode)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s: %s", mode, out)
	}
}

func TestLogLaunchWarnsOnlyWhenOff(t *testing.T) {
	if raw := os.Getenv("MANIFOLD_TEST_LAUNCH_LOG"); raw != "" {
		LogLaunch(config.SandboxResolution{Mode: config.SandboxMode(raw)})
		return
	}
	for _, mode := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModeOff} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLogLaunchWarnsOnlyWhenOff$")
		cmd.Env = append(os.Environ(), "MANIFOLD_TEST_LAUNCH_LOG="+string(mode))
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		require.NoError(t, cmd.Run())
		assert.Equal(t, mode == config.SandboxModeOff, strings.Contains(stderr.String(), "WARNING: sandbox mode off"), string(mode))
	}
}
