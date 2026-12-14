package workspaces

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

func newLegacyManager(workdir string) *LegacyWorkspaceManager {
	return &LegacyWorkspaceManager{workdir: workdir, mode: "legacy"}
}

func TestNewManager_LegacyMode(t *testing.T) {
	cfg := &config.Config{
		Workdir: "/tmp/test-workdir",
	}

	mgr := NewManager(cfg, Callbacks{})
	assert.NotNil(t, mgr)
	assert.Equal(t, "legacy", mgr.Mode())
}

func TestNewManager_DefaultMode(t *testing.T) {
	cfg := &config.Config{
		Workdir: "/tmp/test-workdir",
	}

	mgr := NewManager(cfg, Callbacks{})
	assert.NotNil(t, mgr)
	assert.Equal(t, "legacy", mgr.Mode())
}

func TestLegacyWorkspaceManager_Checkout_EmptyProjectID(t *testing.T) {
	mgr := newLegacyManager("/tmp/test-workdir")

	ws, err := mgr.Checkout(context.Background(), 123, "", "session-1")
	require.NoError(t, err)
	assert.Equal(t, int64(123), ws.UserID)
	assert.Equal(t, "", ws.ProjectID)
	assert.Equal(t, "session-1", ws.SessionID)
	assert.Equal(t, "", ws.BaseDir)
	assert.Equal(t, "legacy", ws.Mode)
}

func TestLegacyWorkspaceManager_Checkout_InvalidProjectID(t *testing.T) {
	mgr := newLegacyManager("/tmp/test-workdir")

	tests := []struct {
		name      string
		projectID string
	}{
		{"path traversal with ..", "../escape"},
		{"path traversal in middle", "foo/../bar"},
		{"absolute path unix", "/etc/passwd"},
		{"double dots", ".."},
		{"hidden traversal", "foo/.."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := mgr.Checkout(context.Background(), 123, tt.projectID, "session-1")
			assert.ErrorIs(t, err, ErrInvalidProjectID)
		})
	}
}

func TestLegacyWorkspaceManager_Checkout_ProjectNotFound(t *testing.T) {
	tmpDir := t.TempDir()
	mgr := newLegacyManager(tmpDir)

	// Create the users/123/projects directory but not the project itself
	projectsDir := filepath.Join(tmpDir, "users", "123", "projects")
	require.NoError(t, os.MkdirAll(projectsDir, 0755))

	_, err := mgr.Checkout(context.Background(), 123, "nonexistent-project", "session-1")
	assert.ErrorIs(t, err, ErrProjectNotFound)
}

func TestLegacyWorkspaceManager_Checkout_Success(t *testing.T) {
	tmpDir := t.TempDir()
	mgr := newLegacyManager(tmpDir)

	// Create the project directory structure
	projectDir := filepath.Join(tmpDir, "users", "42", "projects", "my-project")
	require.NoError(t, os.MkdirAll(projectDir, 0755))

	ws, err := mgr.Checkout(context.Background(), 42, "my-project", "session-xyz")
	require.NoError(t, err)

	assert.Equal(t, int64(42), ws.UserID)
	assert.Equal(t, "my-project", ws.ProjectID)
	assert.Equal(t, "session-xyz", ws.SessionID)
	assert.Equal(t, "legacy", ws.Mode)

	// BaseDir should be the absolute path to the project
	absProjectDir, _ := filepath.Abs(projectDir)
	assert.Equal(t, absProjectDir, ws.BaseDir)
}

func TestLegacyWorkspaceManagerCheckoutMountedProject(t *testing.T) {
	t.Parallel()
	workdir := t.TempDir()
	mountedRoot := t.TempDir()
	projectDir := filepath.Join(workdir, "users", "0", "projects", "mounted-project")
	require.NoError(t, os.MkdirAll(filepath.Join(projectDir, ".meta"), 0o755))
	metadata, err := json.Marshal(map[string]string{"rootPath": mountedRoot})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, ".meta", "project.json"), metadata, 0o644))

	workspace, err := newLegacyManager(workdir).Checkout(context.Background(), 0, "mounted-project", "session")
	require.NoError(t, err)
	resolvedRoot, err := filepath.EvalSymlinks(mountedRoot)
	require.NoError(t, err)
	assert.Equal(t, resolvedRoot, workspace.BaseDir)
	assert.Equal(t, "mounted", workspace.Mode)
}

func TestLegacyWorkspaceManager_Checkout_WithUserID0(t *testing.T) {
	tmpDir := t.TempDir()
	mgr := newLegacyManager(tmpDir)

	// Create project for system user (ID 0)
	projectDir := filepath.Join(tmpDir, "users", "0", "projects", "system-project")
	require.NoError(t, os.MkdirAll(projectDir, 0755))

	ws, err := mgr.Checkout(context.Background(), 0, "system-project", "")
	require.NoError(t, err)

	assert.Equal(t, int64(0), ws.UserID)
	assert.Equal(t, "system-project", ws.ProjectID)
	assert.NotEmpty(t, ws.BaseDir)
}

func TestLegacyWorkspaceManager_Commit_Noop(t *testing.T) {
	mgr := newLegacyManager("/tmp/test-workdir")

	ws := Workspace{
		UserID:    123,
		ProjectID: "test-project",
		SessionID: "session-1",
		BaseDir:   "/tmp/test-workdir/users/123/projects/test-project",
		Mode:      "legacy",
	}

	// Commit should be a no-op and return nil
	err := mgr.Commit(context.Background(), ws)
	assert.NoError(t, err)
}

func TestLegacyWorkspaceManager_Commit_InvalidatesSkillsCache(t *testing.T) {
	var invalidated []string
	mgr := NewManager(&config.Config{}, Callbacks{InvalidateSkills: func(key string) {
		invalidated = append(invalidated, key)
	}})

	ws := Workspace{
		UserID:    123,
		ProjectID: "test-project",
		SessionID: "session-1",
		BaseDir:   "/tmp/test-workdir/users/123/projects/test-project",
		Mode:      "legacy",
	}

	err := mgr.Commit(context.Background(), ws)
	assert.NoError(t, err)
	assert.Equal(t, []string{"test-project", "/tmp/test-workdir/users/123/projects/test-project"}, invalidated)
}

func TestLegacyWorkspaceManager_Cleanup_Noop(t *testing.T) {
	mgr := newLegacyManager("/tmp/test-workdir")

	ws := Workspace{
		UserID:    123,
		ProjectID: "test-project",
		SessionID: "session-1",
		BaseDir:   "/tmp/test-workdir/users/123/projects/test-project",
		Mode:      "legacy",
	}

	// Cleanup should be a no-op and return nil
	err := mgr.Cleanup(context.Background(), ws)
	assert.NoError(t, err)
}

func TestValidateProjectID(t *testing.T) {
	tests := []struct {
		name      string
		projectID string
		want      string
		wantErr   error
	}{
		{"empty string", "", "", nil},
		{"simple id", "my-project", "my-project", nil},
		{"uuid style", "abc123-def456", "abc123-def456", nil},
		{"with numbers", "project123", "project123", nil},
		{"path separators", "a/b", "", ErrInvalidProjectID},
		{"windows separators", `a\\b`, "", ErrInvalidProjectID},
		{"path traversal", "../escape", "", ErrInvalidProjectID},
		{"absolute path", "/etc/passwd", "", ErrInvalidProjectID},
		{"double dots", "..", "", ErrInvalidProjectID},
		{"hidden traversal", "foo/..", "", ErrInvalidProjectID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateProjectID(tt.projectID)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.want, got)
			}
		})
	}
}

func TestLegacyWorkspaceManager_Mode(t *testing.T) {
	mgr := newLegacyManager("/tmp/workdir")
	assert.Equal(t, "legacy", mgr.Mode())
}

func TestManagerCallbacksAreLocal(t *testing.T) {
	for _, project := range []string{"alpha", "beta"} {
		t.Run(project, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			path := filepath.Join(root, "users", "42", "projects", project)
			require.NoError(t, os.MkdirAll(path, 0700))
			var checked []string
			var invalidated []string
			manager := NewManager(&config.Config{Workdir: root}, Callbacks{
				Checkout: func(ctx context.Context, userID int64, id, dir string) {
					assert.Equal(t, int64(42), userID)
					assert.Equal(t, project, id)
					assert.Equal(t, path, dir)
					checked = append(checked, id)
				},
				InvalidateSkills: func(key string) { invalidated = append(invalidated, key) },
			})
			empty, err := manager.Checkout(t.Context(), 42, "", "session")
			require.NoError(t, err)
			require.NoError(t, manager.Commit(t.Context(), empty))
			_, err = manager.Checkout(t.Context(), 42, "missing", "session")
			require.ErrorIs(t, err, ErrProjectNotFound)
			ws, err := manager.Checkout(t.Context(), 42, project, "session")
			require.NoError(t, err)
			require.NoError(t, manager.Commit(t.Context(), ws))
			require.NoError(t, manager.Commit(t.Context(), Workspace{ProjectID: project, BaseDir: project}))
			require.Equal(t, []string{project}, checked)
			require.Equal(t, []string{project, path, project}, invalidated)
		})
	}
}
