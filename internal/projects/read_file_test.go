package projects

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadFileStaysInsideTheProject(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	svc := NewService(dir, "")
	project, err := svc.CreateProject(t.Context(), 1, "Notes")
	require.NoError(t, err)
	root := filepath.Join(dir, "users", "1", "projects", project.ID)
	secret := filepath.Join(dir, "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("secret"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "note.txt"), []byte("hello"), 0o600))

	for _, path := range []string{"note.txt", "/note.txt"} {
		file, err := svc.ReadFile(t.Context(), 1, project.ID, path)
		require.NoError(t, err, path)
		content, err := io.ReadAll(file)
		require.NoError(t, err)
		require.NoError(t, file.Close())
		require.Equal(t, "hello", string(content))
	}
	paths := []string{"", "/", ".", "missing.txt", "../../../../secret.txt"}
	if os.Symlink(secret, filepath.Join(root, "link.txt")) == nil {
		paths = append(paths, "link.txt")
	}
	for _, path := range paths {
		file, err := svc.ReadFile(t.Context(), 1, project.ID, path)
		if err == nil {
			_ = file.Close()
		}
		require.Error(t, err, path)
	}
	_, err = svc.ReadFile(t.Context(), 2, project.ID, "note.txt")
	require.Error(t, err, "another owner cannot read the project")
}

func TestFileOperationsDoNotFollowLinksOut(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	svc := NewService(dir, "")
	project, err := svc.CreateProject(t.Context(), 1, "Notes")
	require.NoError(t, err)
	root := filepath.Join(dir, "users", "1", "projects", project.ID)
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("secret"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "note.txt"), []byte("hello"), 0o600))
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Skipf("links are unavailable: %v", err)
	}
	require.NoError(t, os.Symlink(secret, filepath.Join(root, "file")))

	ctx := t.Context()
	require.Error(t, svc.UploadFile(ctx, 1, project.ID, "out", "secret.txt", strings.NewReader("changed")))
	require.Error(t, svc.UploadFile(ctx, 1, project.ID, "", "file", strings.NewReader("changed")))
	require.Error(t, svc.DeleteFile(ctx, 1, project.ID, "out/secret.txt"))
	require.Error(t, svc.MovePath(ctx, 1, project.ID, "out/secret.txt", "taken.txt"))
	require.Error(t, svc.MovePath(ctx, 1, project.ID, "note.txt", "out/note.txt"))
	require.Error(t, svc.CreateDir(ctx, 1, project.ID, "out/made"))

	content, err := os.ReadFile(secret)
	require.NoError(t, err)
	require.Equal(t, "secret", string(content))
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	// A link that stays inside the project still works.
	require.NoError(t, os.Symlink("note.txt", filepath.Join(root, "alias.txt")))
	file, err := svc.ReadFile(ctx, 1, project.ID, "alias.txt")
	require.NoError(t, err)
	require.NoError(t, file.Close())
}
