package projects

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestContentRootForManagedProject(t *testing.T) {
	t.Parallel()

	workdir := t.TempDir()
	svc := NewService(workdir, "")
	ctx := context.Background()

	created, err := svc.CreateProject(ctx, 7, "Example")
	require.NoError(t, err)

	root, err := svc.ContentRoot(ctx, 7, created.ID)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(workdir, "users", "7", "projects", created.ID), root)
	require.DirExists(t, root)
}

func TestContentRootRejectsUnknownProject(t *testing.T) {
	t.Parallel()

	svc := NewService(t.TempDir(), "")

	_, err := svc.ContentRoot(context.Background(), 1, "does-not-exist")
	require.Error(t, err)
}

// TestContentRootRejectsTraversal guards the sandbox boundary: the project ID
// reaches a filesystem path, so a traversal attempt must not escape the user
// root.
func TestContentRootRejectsTraversal(t *testing.T) {
	t.Parallel()

	svc := NewService(t.TempDir(), "")

	for _, id := range []string{"../escape", "..", "a/../../b"} {
		_, err := svc.ContentRoot(context.Background(), 1, id)
		require.Error(t, err, "id %q must be rejected", id)
	}
}
