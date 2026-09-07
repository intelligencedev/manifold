package projects

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCreateStudioProjectKind checks that a Studio song gets its own project
// kind. Kind is what keeps songs out of the Chat project pickers, so a
// regression here would surface as songs appearing in unrelated selectors.
func TestCreateStudioProjectKind(t *testing.T) {
	t.Parallel()

	svc := NewService(t.TempDir(), "")
	ctx := context.Background()

	created, err := svc.CreateProjectKind(ctx, 1, "First Song", ProjectKindStudio)
	require.NoError(t, err)
	require.Equal(t, ProjectKindStudio, created.Kind)

	studio, err := svc.ListProjectsByKind(ctx, 1, ProjectKindStudio)
	require.NoError(t, err)
	require.Len(t, studio, 1)
	require.Equal(t, created.ID, studio[0].ID)

	chat, err := svc.ListProjects(ctx, 1)
	require.NoError(t, err)
	require.Empty(t, chat, "a studio project must not appear in the default chat listing")
}

// TestContentRootForManagedProject covers the accessor Studio's asset store
// needs: the directory that actually holds files.
func TestContentRootForManagedProject(t *testing.T) {
	t.Parallel()

	workdir := t.TempDir()
	svc := NewService(workdir, "")
	ctx := context.Background()

	created, err := svc.CreateProjectKind(ctx, 7, "Song", ProjectKindStudio)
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
