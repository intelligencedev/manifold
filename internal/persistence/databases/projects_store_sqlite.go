package databases

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	persist "manifold/internal/persistence"
)

type sqliteProjectsStore struct {
	db *sql.DB
}

func NewSQLiteProjectsStore(db *sql.DB) persist.ProjectsStore {
	return &sqliteProjectsStore{db: db}
}

func (s *sqliteProjectsStore) Init(ctx context.Context) error {
	if s.db == nil {
		return errors.New("sqlite projects store requires db")
	}
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS projects (
	id TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL,
	name TEXT NOT NULL,
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	revision INTEGER NOT NULL DEFAULT 1,
	bytes INTEGER NOT NULL DEFAULT 0,
	file_count INTEGER NOT NULL DEFAULT 0,
	storage_backend TEXT NOT NULL DEFAULT 'filesystem'
);
CREATE INDEX IF NOT EXISTS projects_user_updated_idx ON projects(user_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS projects_user_name_idx ON projects(user_id, name);
CREATE TABLE IF NOT EXISTS project_files (
	project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	path TEXT NOT NULL,
	name TEXT NOT NULL,
	is_dir INTEGER NOT NULL DEFAULT 0,
	size INTEGER NOT NULL DEFAULT 0,
	mod_time DATETIME NOT NULL,
	etag TEXT NOT NULL DEFAULT '',
	updated_at DATETIME NOT NULL,
	PRIMARY KEY(project_id, path)
);
CREATE INDEX IF NOT EXISTS project_files_project_path_idx ON project_files(project_id, path);
`)
	return err
}

func (s *sqliteProjectsStore) Create(ctx context.Context, userID int64, name string) (persist.Project, error) {
	if err := s.Init(ctx); err != nil {
		return persist.Project{}, err
	}
	if strings.TrimSpace(name) == "" {
		name = "Untitled"
	}
	now := time.Now().UTC()
	row := s.db.QueryRowContext(ctx, `
INSERT INTO projects(id, user_id, name, created_at, updated_at, revision, bytes, file_count, storage_backend)
VALUES(?, ?, ?, ?, ?, 1, 0, 0, 'filesystem')
RETURNING id, user_id, name, created_at, updated_at, revision, bytes, file_count, storage_backend
`, uuid.NewString(), userID, name, now, now)
	return scanSQLiteProject(row)
}

func (s *sqliteProjectsStore) Get(ctx context.Context, userID int64, projectID string) (persist.Project, error) {
	if err := s.Init(ctx); err != nil {
		return persist.Project{}, err
	}
	row := s.db.QueryRowContext(ctx, `
SELECT id, user_id, name, created_at, updated_at, revision, bytes, file_count, storage_backend
FROM projects
WHERE id = ?`, projectID)
	project, err := scanSQLiteProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return persist.Project{}, persist.ErrNotFound
	}
	if err != nil {
		return persist.Project{}, err
	}
	if project.UserID != userID {
		return persist.Project{}, persist.ErrForbidden
	}
	return project, nil
}

func (s *sqliteProjectsStore) List(ctx context.Context, userID int64) ([]persist.Project, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, user_id, name, created_at, updated_at, revision, bytes, file_count, storage_backend
FROM projects
WHERE user_id = ?
ORDER BY updated_at DESC, name ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []persist.Project{}
	for rows.Next() {
		project, err := scanSQLiteProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, project)
	}
	return out, rows.Err()
}

func (s *sqliteProjectsStore) Update(ctx context.Context, project persist.Project) (persist.Project, error) {
	if err := s.Init(ctx); err != nil {
		return persist.Project{}, err
	}
	now := time.Now().UTC()
	storageBackend := strings.TrimSpace(project.StorageBackend)
	if storageBackend == "" {
		storageBackend = "filesystem"
	}
	row := s.db.QueryRowContext(ctx, `
UPDATE projects
SET name = ?, updated_at = ?, revision = revision + 1, storage_backend = ?
WHERE id = ? AND revision = ? AND user_id = ?
RETURNING id, user_id, name, created_at, updated_at, revision, bytes, file_count, storage_backend
`, project.Name, now, storageBackend, project.ID, project.Revision, project.UserID)
	updated, err := scanSQLiteProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		if _, lookupErr := s.Get(ctx, project.UserID, project.ID); lookupErr != nil {
			return persist.Project{}, lookupErr
		}
		return persist.Project{}, persist.ErrRevisionConflict
	}
	if err != nil {
		return persist.Project{}, err
	}
	return updated, nil
}

func (s *sqliteProjectsStore) UpdateStats(ctx context.Context, projectID string, bytes int64, fileCount int) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `
UPDATE projects
SET bytes = ?, file_count = ?, updated_at = ?
WHERE id = ?`, bytes, fileCount, time.Now().UTC(), projectID)
	if err != nil {
		return err
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		return persist.ErrNotFound
	}
	return nil
}

func (s *sqliteProjectsStore) Delete(ctx context.Context, userID int64, projectID string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id = ? AND user_id = ?`, projectID, userID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 0 {
		return err
	}
	_, err = s.Get(ctx, userID, projectID)
	if errors.Is(err, persist.ErrNotFound) {
		return nil
	}
	return err
}

func (s *sqliteProjectsStore) IndexFile(ctx context.Context, f persist.ProjectFile) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	f.Path = normalizePath(f.Path)
	if f.ModTime.IsZero() {
		f.ModTime = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO project_files(project_id, path, name, is_dir, size, mod_time, etag, updated_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(project_id, path) DO UPDATE SET
	name = excluded.name,
	is_dir = excluded.is_dir,
	size = excluded.size,
	mod_time = excluded.mod_time,
	etag = excluded.etag,
	updated_at = excluded.updated_at
`, f.ProjectID, f.Path, f.Name, f.IsDir, f.Size, f.ModTime.UTC(), f.ETag, time.Now().UTC())
	return err
}

func (s *sqliteProjectsStore) RemoveFileIndex(ctx context.Context, projectID, filePath string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM project_files WHERE project_id = ? AND path = ?`, projectID, normalizePath(filePath))
	return err
}

func (s *sqliteProjectsStore) RemoveFileIndexPrefix(ctx context.Context, projectID, pathPrefix string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	pathPrefix = normalizePath(pathPrefix)
	// Folder names are literal, case-sensitive paths. SQL LIKE also matches
	// siblings when a component contains an underscore or percent sign.
	_, err := s.db.ExecContext(ctx, `
DELETE FROM project_files
WHERE project_id = ? AND (path = ? OR instr(path, ?) = 1)`, projectID, pathPrefix, pathPrefix+"/")
	return err
}

func (s *sqliteProjectsStore) ListFiles(ctx context.Context, projectID, dirPath string) ([]persist.ProjectFile, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	dirPath = normalizePath(dirPath)
	var rows *sql.Rows
	var err error
	if dirPath == "." || dirPath == "" {
		rows, err = s.db.QueryContext(ctx, `
SELECT project_id, path, name, is_dir, size, mod_time, etag, updated_at
FROM project_files
WHERE project_id = ? AND instr(path, '/') = 0
ORDER BY is_dir DESC, name ASC`, projectID)
	} else {
		prefix := dirPath + "/"
		rows, err = s.db.QueryContext(ctx, `
SELECT project_id, path, name, is_dir, size, mod_time, etag, updated_at
FROM project_files
WHERE project_id = ? AND instr(path, ?) = 1 AND instr(substr(path, length(?) + 1), '/') = 0
ORDER BY is_dir DESC, name ASC`, projectID, prefix, prefix)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []persist.ProjectFile{}
	for rows.Next() {
		f, err := scanSQLiteProjectFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *sqliteProjectsStore) GetFile(ctx context.Context, projectID, filePath string) (persist.ProjectFile, error) {
	if err := s.Init(ctx); err != nil {
		return persist.ProjectFile{}, err
	}
	row := s.db.QueryRowContext(ctx, `
SELECT project_id, path, name, is_dir, size, mod_time, etag, updated_at
FROM project_files
WHERE project_id = ? AND path = ?`, projectID, normalizePath(filePath))
	f, err := scanSQLiteProjectFile(row)
	if errors.Is(err, sql.ErrNoRows) {
		return persist.ProjectFile{}, persist.ErrNotFound
	}
	if err != nil {
		return persist.ProjectFile{}, err
	}
	return f, nil
}

func scanSQLiteProject(row interface{ Scan(dest ...any) error }) (persist.Project, error) {
	var project persist.Project
	var storageBackend sql.NullString
	if err := row.Scan(&project.ID, &project.UserID, &project.Name, &project.CreatedAt, &project.UpdatedAt, &project.Revision, &project.Bytes, &project.FileCount, &storageBackend); err != nil {
		return persist.Project{}, err
	}
	if storageBackend.Valid {
		project.StorageBackend = storageBackend.String
	}
	return project, nil
}

func scanSQLiteProjectFile(row interface{ Scan(dest ...any) error }) (persist.ProjectFile, error) {
	var f persist.ProjectFile
	if err := row.Scan(&f.ProjectID, &f.Path, &f.Name, &f.IsDir, &f.Size, &f.ModTime, &f.ETag, &f.UpdatedAt); err != nil {
		return persist.ProjectFile{}, err
	}
	return f, nil
}
