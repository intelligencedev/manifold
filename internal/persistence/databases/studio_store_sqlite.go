package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	persist "manifold/internal/persistence"
)

type sqliteStudioStore struct {
	db *sql.DB
}

// NewSQLiteStudioStore returns a SQLite-backed Studio project store.
func NewSQLiteStudioStore(db *sql.DB) persist.StudioProjectStore {
	return &sqliteStudioStore{db: db}
}

func (s *sqliteStudioStore) Init(ctx context.Context) error {
	if s.db == nil {
		return errors.New("sqlite studio store requires db")
	}
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS studio_projects (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL DEFAULT 0,
	project_id TEXT NOT NULL,
	manifold_project_id TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL,
	document TEXT NOT NULL CHECK (json_valid(document)),
	version INTEGER NOT NULL DEFAULT 1,
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	UNIQUE(user_id, project_id)
);`)
	return err
}

func (s *sqliteStudioStore) ListProjects(ctx context.Context, userID int64) ([]persist.StudioProject, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT project_id, manifold_project_id, name, document, version, created_at, updated_at
FROM studio_projects
WHERE user_id = ?
ORDER BY updated_at DESC, project_id`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []persist.StudioProject{}
	for rows.Next() {
		project, err := scanSQLiteStudioProject(rows, userID)
		if err != nil {
			return nil, err
		}
		out = append(out, project)
	}
	return out, rows.Err()
}

func (s *sqliteStudioStore) GetProject(ctx context.Context, userID int64, projectID string) (persist.StudioProject, bool, error) {
	if err := s.Init(ctx); err != nil {
		return persist.StudioProject{}, false, err
	}
	row := s.db.QueryRowContext(ctx, `
SELECT project_id, manifold_project_id, name, document, version, created_at, updated_at
FROM studio_projects
WHERE user_id = ? AND project_id = ?`, userID, projectID)

	project, err := scanSQLiteStudioProject(row, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return persist.StudioProject{}, false, nil
	}
	if err != nil {
		return persist.StudioProject{}, false, err
	}
	return project, true, nil
}

func (s *sqliteStudioStore) CreateProject(ctx context.Context, userID int64, record persist.StudioProject) (persist.StudioProject, error) {
	if err := s.Init(ctx); err != nil {
		return persist.StudioProject{}, err
	}
	now := time.Now().UTC()
	record.UserID = userID
	record.Version = 1
	record.CreatedAt = now
	record.UpdatedAt = now

	// UNIQUE(user_id, project_id) makes a duplicate an error rather than an
	// overwrite, which is what callers want: creating a song that already exists
	// is a bug, not an update.
	_, err := s.db.ExecContext(ctx, `
INSERT INTO studio_projects (user_id, project_id, manifold_project_id, name, document, version, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		userID, record.ProjectID, record.ManifoldProjectID, record.Name,
		string(record.Document), record.Version, record.CreatedAt, record.UpdatedAt)
	if err != nil {
		return persist.StudioProject{}, fmt.Errorf("studio: create project %q: %w", record.ProjectID, err)
	}
	return record, nil
}

func (s *sqliteStudioStore) ReplaceProject(ctx context.Context, userID int64, record persist.StudioProject, expectedVersion int64) (persist.StudioProject, error) {
	if err := s.Init(ctx); err != nil {
		return persist.StudioProject{}, err
	}
	now := time.Now().UTC()

	// The version predicate is in the UPDATE itself so the compare-and-set is a
	// single statement: checking first and writing second would race two clients
	// that both read the same version.
	result, err := s.db.ExecContext(ctx, `
UPDATE studio_projects
SET manifold_project_id = ?, name = ?, document = ?, version = version + 1, updated_at = ?
WHERE user_id = ? AND project_id = ? AND version = ?`,
		record.ManifoldProjectID, record.Name, string(record.Document), now,
		userID, record.ProjectID, expectedVersion)
	if err != nil {
		return persist.StudioProject{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return persist.StudioProject{}, err
	}
	if affected == 0 {
		// No row matched: either the project is gone or the version is stale.
		// Distinguish them so the caller can return 404 vs 409.
		if _, ok, getErr := s.GetProject(ctx, userID, record.ProjectID); getErr != nil {
			return persist.StudioProject{}, getErr
		} else if !ok {
			return persist.StudioProject{}, fmt.Errorf("studio: project %q not found", record.ProjectID)
		}
		return persist.StudioProject{}, persist.ErrStudioVersionConflict
	}

	updated, _, err := s.GetProject(ctx, userID, record.ProjectID)
	if err != nil {
		return persist.StudioProject{}, err
	}
	return updated, nil
}

func (s *sqliteStudioStore) DeleteProject(ctx context.Context, userID int64, projectID string) (bool, error) {
	if err := s.Init(ctx); err != nil {
		return false, err
	}
	result, err := s.db.ExecContext(ctx,
		`DELETE FROM studio_projects WHERE user_id = ? AND project_id = ?`, userID, projectID)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// rowScanner covers both *sql.Row and *sql.Rows so one scan helper serves the
// single-row and multi-row paths.
type rowScanner interface {
	Scan(dest ...any) error
}

func scanSQLiteStudioProject(scanner rowScanner, userID int64) (persist.StudioProject, error) {
	var (
		project  persist.StudioProject
		document string
	)
	if err := scanner.Scan(
		&project.ProjectID,
		&project.ManifoldProjectID,
		&project.Name,
		&document,
		&project.Version,
		&project.CreatedAt,
		&project.UpdatedAt,
	); err != nil {
		return persist.StudioProject{}, err
	}
	project.UserID = userID
	project.Document = json.RawMessage(document)
	return project, nil
}
