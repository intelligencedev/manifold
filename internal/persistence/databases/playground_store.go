package databases

import (
	"context"
	"database/sql"
	"fmt"
)

// PlaygroundStore persists playground entities in SQLite.
type PlaygroundStore struct {
	db *sql.DB
}

// NewSQLitePlaygroundStore creates the SQLite playground store and ensures schema exists.
func NewSQLitePlaygroundStore(ctx context.Context, db *sql.DB) (*PlaygroundStore, error) {
	store := &PlaygroundStore{db: db}
	if err := store.initSchema(ctx); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *PlaygroundStore) initSchema(ctx context.Context) error {
	return s.initSQLiteSchema(ctx)
}

func (s *PlaygroundStore) initSQLiteSchema(ctx context.Context) error {
	if s.db == nil {
		return fmt.Errorf("sqlite playground store requires db")
	}
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS playground_prompts (
	id TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL DEFAULT 0,
	payload TEXT NOT NULL,
	CHECK (json_valid(payload))
);
CREATE TABLE IF NOT EXISTS playground_prompt_versions (
	id TEXT PRIMARY KEY,
	prompt_id TEXT NOT NULL,
	created_at DATETIME NOT NULL,
	user_id INTEGER NOT NULL DEFAULT 0,
	payload TEXT NOT NULL,
	CHECK (json_valid(payload))
);
CREATE TABLE IF NOT EXISTS playground_datasets (
	id TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL DEFAULT 0,
	payload TEXT NOT NULL,
	CHECK (json_valid(payload))
);
CREATE TABLE IF NOT EXISTS playground_snapshots (
	id TEXT NOT NULL,
	dataset_id TEXT NOT NULL,
	created_at DATETIME NOT NULL,
	user_id INTEGER NOT NULL DEFAULT 0,
	payload TEXT NOT NULL,
	PRIMARY KEY (dataset_id, id),
	CHECK (json_valid(payload))
);
CREATE TABLE IF NOT EXISTS playground_rows (
	dataset_id TEXT NOT NULL,
	snapshot_id TEXT NOT NULL,
	row_id TEXT NOT NULL,
	user_id INTEGER NOT NULL DEFAULT 0,
	payload TEXT NOT NULL,
	PRIMARY KEY (dataset_id, snapshot_id, row_id),
	CHECK (json_valid(payload))
);
CREATE TABLE IF NOT EXISTS playground_experiments (
	id TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL DEFAULT 0,
	payload TEXT NOT NULL,
	CHECK (json_valid(payload))
);
CREATE TABLE IF NOT EXISTS playground_runs (
	id TEXT PRIMARY KEY,
	experiment_id TEXT NOT NULL,
	user_id INTEGER NOT NULL DEFAULT 0,
	payload TEXT NOT NULL,
	CHECK (json_valid(payload))
);
CREATE TABLE IF NOT EXISTS playground_run_results (
	id TEXT PRIMARY KEY,
	run_id TEXT NOT NULL,
	user_id INTEGER NOT NULL DEFAULT 0,
	payload TEXT NOT NULL,
	CHECK (json_valid(payload))
);
CREATE INDEX IF NOT EXISTS idx_pg_prompts_user ON playground_prompts(user_id);
CREATE INDEX IF NOT EXISTS idx_pg_prompt_versions_user ON playground_prompt_versions(user_id);
CREATE INDEX IF NOT EXISTS idx_pg_datasets_user ON playground_datasets(user_id);
CREATE INDEX IF NOT EXISTS idx_pg_snapshots_user ON playground_snapshots(user_id);
CREATE INDEX IF NOT EXISTS idx_pg_rows_user ON playground_rows(user_id);
CREATE INDEX IF NOT EXISTS idx_pg_experiments_user ON playground_experiments(user_id);
CREATE INDEX IF NOT EXISTS idx_pg_runs_user ON playground_runs(user_id);
CREATE INDEX IF NOT EXISTS idx_pg_run_results_user ON playground_run_results(user_id);
`)
	return err
}
