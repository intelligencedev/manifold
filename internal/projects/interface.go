package projects

import (
	"context"
	"io"
)

// ProjectService defines the interface for project storage operations.
// Implementations include filesystem-backed (Service).
type ProjectService interface {
	// CreateProject creates a new project for the given user.
	CreateProject(ctx context.Context, userID int64, name string) (Project, error)
	CreateProjectKind(ctx context.Context, userID int64, name string, kind string) (Project, error)
	MountProject(ctx context.Context, userID int64, name, rootPath string) (Project, error)
	UnmountProject(ctx context.Context, userID int64, projectID string) error

	// DeleteProject removes an internally managed (non-mounted) project and its files.
	DeleteProject(ctx context.Context, userID int64, projectID string) error

	// DeleteTemporaryProject removes an internally managed temporary project.
	DeleteTemporaryProject(ctx context.Context, userID int64, projectID string) error

	// ListProjects returns all projects for a user.
	ListProjects(ctx context.Context, userID int64) ([]Project, error)
	ListProjectsWithUsage(ctx context.Context, userID int64, includeUsage bool) ([]Project, error)
	ListProjectsByKind(ctx context.Context, userID int64, kind string) ([]Project, error)
	ListProjectsByKindWithUsage(ctx context.Context, userID int64, kind string, includeUsage bool) ([]Project, error)

	// ContentRoot returns the directory holding a project's files, resolving a
	// mounted host folder to its mount target.
	ContentRoot(ctx context.Context, userID int64, projectID string) (string, error)

	// ListTree lists entries directly under path within a project.
	ListTree(ctx context.Context, userID int64, projectID, path string) ([]FileEntry, error)

	// UploadFile writes a file into a project at the given path.
	UploadFile(ctx context.Context, userID int64, projectID, path, name string, r io.Reader) error

	// DeleteFile removes a file or directory from a project.
	DeleteFile(ctx context.Context, userID int64, projectID, path string) error

	// MovePath relocates a file or directory within a project.
	MovePath(ctx context.Context, userID int64, projectID, from, to string) error

	// CreateDir creates a directory within a project.
	CreateDir(ctx context.Context, userID int64, projectID, path string) error

	// ReadFile opens a file for reading.
	ReadFile(ctx context.Context, userID int64, projectID, path string) (io.ReadCloser, error)
}

// Ensure Service implements ProjectService.
var _ ProjectService = (*Service)(nil)
