package filetool

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/sandbox"
)

// A mounted desktop project is an arbitrary host folder, never a child of the
// configured workdir, so the static allow-list can never name it. The workspace
// manager validates the mount and authorizes it on the context instead.
func TestBaseDir_AcceptsAuthorizedMountedRoot(t *testing.T) {
	t.Parallel()

	workdir := t.TempDir()
	mounted := t.TempDir()
	guard := newRootGuard([]string{workdir})

	_, err := guard.baseDir(sandbox.WithBaseDir(context.Background(), mounted))
	require.Error(t, err, "an unauthorized outside root must stay rejected")

	got, err := guard.baseDir(sandbox.WithAuthorizedRoot(context.Background(), mounted))
	require.NoError(t, err, "authorized mounted root must be accepted")
	require.Equal(t, mounted, got)
}

// Authorizing a mount must not become a way to reach anything above it.
func TestBaseDir_AuthorizedRootDoesNotWidenToParent(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	mounted := filepath.Join(parent, "project")
	require.NoError(t, os.Mkdir(mounted, 0o755))
	guard := newRootGuard([]string{t.TempDir()})

	// Authorize the mount, then point the base dir at its parent.
	ctx := sandbox.WithBaseDir(sandbox.WithAuthorizedRoot(context.Background(), mounted), parent)
	_, err := guard.baseDir(ctx)
	require.Error(t, err, "a base dir above the authorized root must be rejected")
}

// file_read against a mounted project is the reported failure.
func TestReadTool_ReadsFromAuthorizedMountedRoot(t *testing.T) {
	t.Parallel()

	mounted := t.TempDir()
	const want = "mounted content"
	require.NoError(t, os.WriteFile(filepath.Join(mounted, "notes.md"), []byte(want), 0o644))

	tool := NewReadTool([]string{t.TempDir()}, 0)
	ctx := sandbox.WithAuthorizedRoot(context.Background(), mounted)

	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"notes.md"}`))
	require.NoError(t, err, "file_read must work inside a mounted project")

	resp := respAny.(readResult)
	require.True(t, resp.OK)
	require.Equal(t, want, resp.Content)
}

// Writes must reach mounted folders too, or edits silently fail for the user.
func TestWriteTool_WritesIntoAuthorizedMountedRoot(t *testing.T) {
	t.Parallel()

	mounted := t.TempDir()
	tool := NewWriteTool([]string{t.TempDir()}, 0)
	ctx := sandbox.WithAuthorizedRoot(context.Background(), mounted)

	_, err := tool.Call(ctx, json.RawMessage(`{"path":"out.txt","content":"written"}`))
	require.NoError(t, err, "file_write must work inside a mounted project")

	got, err := os.ReadFile(filepath.Join(mounted, "out.txt"))
	require.NoError(t, err)
	require.Equal(t, "written", string(got))
}
