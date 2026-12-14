package workspaces

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"manifold/internal/config"
	"manifold/internal/validation"
)

// ErrInvalidProjectID indicates the project_id value is malformed or attempts path traversal.
var ErrInvalidProjectID = validation.ErrInvalidProjectID

// ErrInvalidSessionID indicates the session_id value is malformed or attempts path traversal.
var ErrInvalidSessionID = validation.ErrInvalidSessionID

// ErrProjectNotFound indicates the requested project does not exist.
var ErrProjectNotFound = errors.New("project not found")

// SkillsInvalidationFunc is called when skills need to be invalidated for a project.
// The callback receives the cache key to invalidate, which may be a logical
// project ID or a workspace path fallback.
type SkillsInvalidationFunc func(cacheKey string)

// Callbacks belong to one workspace manager. Both are optional.
type Callbacks struct {
	Checkout         func(ctx context.Context, userID int64, projectID, workspacePath string)
	InvalidateSkills SkillsInvalidationFunc
}

func (m *LegacyWorkspaceManager) notifySkillsInvalidation(ws Workspace) {
	invalidate := m.callbacks.InvalidateSkills
	if invalidate == nil {
		return
	}
	if ws.ProjectID != "" {
		invalidate(ws.ProjectID)
	}
	if ws.BaseDir != "" && ws.BaseDir != ws.ProjectID {
		invalidate(ws.BaseDir)
	}
}

// Workspace represents a checked-out working directory for an agent run.
type Workspace struct {
	// UserID is the owning user's identifier.
	UserID int64
	// ProjectID is the logical project identifier.
	ProjectID string
	// SessionID is the chat session identifier (for per-session workspaces).
	SessionID string
	// BaseDir is the local filesystem path where tools operate.
	BaseDir string
	// Mode indicates the workspace strategy (currently "legacy").
	Mode string
}

// WorkspaceManager abstracts workspace checkout, commit, and cleanup operations.
// The current implementation supports legacy (direct project dir) strategy only.
type WorkspaceManager interface {
	// Checkout prepares a workspace for the given user, project, and session.
	// For legacy mode, this returns the existing project directory.
	Checkout(ctx context.Context, userID int64, projectID, sessionID string) (Workspace, error)

	// Commit persists any changes from the workspace back to durable storage.
	// For legacy mode, this is a no-op since changes are already on disk.
	Commit(ctx context.Context, ws Workspace) error

	// For legacy mode, this is a no-op.
	Cleanup(ctx context.Context, ws Workspace) error

	// Mode returns the workspace mode ("legacy").
	Mode() string
}

// NewManager creates a WorkspaceManager based on configuration.
func NewManager(cfg *config.Config, callbacks Callbacks) WorkspaceManager {
	return &LegacyWorkspaceManager{
		workdir: cfg.Workdir, callbacks: callbacks,
		mode: "legacy",
	}
}

// LegacyWorkspaceManager implements WorkspaceManager using direct project directories.
// Checkout returns the existing project path; Commit and Cleanup are no-ops.
type LegacyWorkspaceManager struct {
	callbacks Callbacks
	workdir   string
	mode      string
}

// Mode returns "legacy".
func (m *LegacyWorkspaceManager) Mode() string {
	return m.mode
}

// Checkout validates the project ID and returns the project directory as the workspace.
// It performs strict path traversal checks to prevent sandbox escapes.
func (m *LegacyWorkspaceManager) Checkout(ctx context.Context, userID int64, projectID, sessionID string) (Workspace, error) {
	ws := Workspace{
		UserID:    userID,
		ProjectID: projectID,
		SessionID: sessionID,
		Mode:      m.mode,
	}

	// Empty project ID means no workspace scoping
	if projectID == "" {
		return ws, nil
	}

	cleanPID, err := ValidateProjectID(projectID)
	if err != nil {
		return Workspace{}, err
	}

	baseRoot := filepath.Join(m.workdir, "users", fmt.Sprint(userID), "projects")
	base := filepath.Join(baseRoot, cleanPID)

	absBaseRoot, err := filepath.Abs(baseRoot)
	if err != nil {
		return Workspace{}, fmt.Errorf("resolve base root: %w", err)
	}
	absBase, err := filepath.Abs(base)
	if err != nil {
		return Workspace{}, fmt.Errorf("resolve base: %w", err)
	}

	// Ensure the resolved path is within the projects directory
	relBase, err := filepath.Rel(absBaseRoot, absBase)
	if err != nil || relBase == "." || strings.HasPrefix(relBase, ".."+string(os.PathSeparator)) || relBase == ".." {
		return Workspace{}, ErrInvalidProjectID
	}

	// Verify the project directory exists
	st, err := os.Stat(absBase)
	if err != nil || !st.IsDir() {
		return Workspace{}, ErrProjectNotFound
	}

	metaPath := filepath.Join(absBase, ".meta", "project.json")
	if data, readErr := os.ReadFile(metaPath); readErr == nil {
		var meta struct {
			RootPath string `json:"rootPath"`
		}
		if json.Unmarshal(data, &meta) == nil && strings.TrimSpace(meta.RootPath) != "" {
			mountedRoot, resolveErr := filepath.EvalSymlinks(meta.RootPath)
			if resolveErr != nil {
				return Workspace{}, ErrProjectNotFound
			}
			mountedInfo, statErr := os.Stat(mountedRoot)
			if statErr != nil || !mountedInfo.IsDir() {
				return Workspace{}, ErrProjectNotFound
			}
			absBase = mountedRoot
			ws.Mode = "mounted"
		}
	}

	ws.BaseDir = absBase

	// Notify MCP pool of workspace checkout
	if checkout := m.callbacks.Checkout; checkout != nil {
		checkout(ctx, ws.UserID, ws.ProjectID, ws.BaseDir)
	}

	return ws, nil
}

// Commit invalidates cached skills because changes are written directly to disk.
func (m *LegacyWorkspaceManager) Commit(ctx context.Context, ws Workspace) error {
	m.notifySkillsInvalidation(ws)
	return nil
}

func (m *LegacyWorkspaceManager) Cleanup(ctx context.Context, ws Workspace) error {
	return nil
}

// ValidateProjectID checks if a project ID is safe for use in filesystem paths.
// Deprecated: Use validation.ProjectID directly for new code.
func ValidateProjectID(projectID string) (string, error) {
	return validation.ProjectID(projectID)
}
