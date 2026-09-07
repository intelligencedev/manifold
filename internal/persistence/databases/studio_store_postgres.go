package databases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	persist "manifold/internal/persistence"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPostgresStudioStore returns a Postgres-backed Studio project store. A nil
// pool yields the in-memory store, matching the Warpp store's behavior so a
// misconfigured Postgres backend degrades rather than panicking.
func NewPostgresStudioStore(pool *pgxpool.Pool) persist.StudioProjectStore {
	if pool == nil {
		return NewMemoryStudioStore()
	}
	return &pgStudioStore{pool: pool}
}

type pgStudioStore struct {
	pool *pgxpool.Pool
}

func (s *pgStudioStore) Init(ctx context.Context) error {
	if s.pool == nil {
		return errors.New("postgres studio store requires pool")
	}
	_, err := s.pool.Exec(ctx, `
CREATE TABLE IF NOT EXISTS studio_projects (
	id BIGSERIAL PRIMARY KEY,
	user_id BIGINT NOT NULL DEFAULT 0,
	project_id TEXT NOT NULL,
	manifold_project_id TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL,
	document JSONB NOT NULL,
	version BIGINT NOT NULL DEFAULT 1,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	UNIQUE(user_id, project_id)
);`)
	return err
}

func (s *pgStudioStore) ListProjects(ctx context.Context, userID int64) ([]persist.StudioProject, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
SELECT project_id, manifold_project_id, name, document, version, created_at, updated_at
FROM studio_projects
WHERE user_id = $1
ORDER BY updated_at DESC, project_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []persist.StudioProject{}
	for rows.Next() {
		project, err := scanPGStudioProject(rows, userID)
		if err != nil {
			return nil, err
		}
		out = append(out, project)
	}
	return out, rows.Err()
}

func (s *pgStudioStore) GetProject(ctx context.Context, userID int64, projectID string) (persist.StudioProject, bool, error) {
	if err := s.Init(ctx); err != nil {
		return persist.StudioProject{}, false, err
	}
	row := s.pool.QueryRow(ctx, `
SELECT project_id, manifold_project_id, name, document, version, created_at, updated_at
FROM studio_projects
WHERE user_id = $1 AND project_id = $2`, userID, projectID)

	project, err := scanPGStudioProject(row, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return persist.StudioProject{}, false, nil
	}
	if err != nil {
		return persist.StudioProject{}, false, err
	}
	return project, true, nil
}

func (s *pgStudioStore) CreateProject(ctx context.Context, userID int64, record persist.StudioProject) (persist.StudioProject, error) {
	if err := s.Init(ctx); err != nil {
		return persist.StudioProject{}, err
	}
	now := time.Now().UTC()
	record.UserID = userID
	record.Version = 1
	record.CreatedAt = now
	record.UpdatedAt = now

	_, err := s.pool.Exec(ctx, `
INSERT INTO studio_projects (user_id, project_id, manifold_project_id, name, document, version, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		userID, record.ProjectID, record.ManifoldProjectID, record.Name,
		[]byte(record.Document), record.Version, record.CreatedAt, record.UpdatedAt)
	if err != nil {
		return persist.StudioProject{}, fmt.Errorf("studio: create project %q: %w", record.ProjectID, err)
	}
	return record, nil
}

func (s *pgStudioStore) ReplaceProject(ctx context.Context, userID int64, record persist.StudioProject, expectedVersion int64) (persist.StudioProject, error) {
	if err := s.Init(ctx); err != nil {
		return persist.StudioProject{}, err
	}
	// Compare-and-set in one statement; see the SQLite implementation for why.
	tag, err := s.pool.Exec(ctx, `
UPDATE studio_projects
SET manifold_project_id = $1, name = $2, document = $3, version = version + 1, updated_at = $4
WHERE user_id = $5 AND project_id = $6 AND version = $7`,
		record.ManifoldProjectID, record.Name, []byte(record.Document), time.Now().UTC(),
		userID, record.ProjectID, expectedVersion)
	if err != nil {
		return persist.StudioProject{}, err
	}
	if tag.RowsAffected() == 0 {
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

func (s *pgStudioStore) DeleteProject(ctx context.Context, userID int64, projectID string) (bool, error) {
	if err := s.Init(ctx); err != nil {
		return false, err
	}
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM studio_projects WHERE user_id = $1 AND project_id = $2`, userID, projectID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func scanPGStudioProject(scanner rowScanner, userID int64) (persist.StudioProject, error) {
	var (
		project  persist.StudioProject
		document []byte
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
