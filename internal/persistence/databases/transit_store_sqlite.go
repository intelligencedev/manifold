package databases

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	persist "manifold/internal/persistence"
	"manifold/internal/transit"
)

type sqliteTransitStore struct {
	db *sql.DB
}

func NewSQLiteTransitStore(db *sql.DB) transit.Store {
	return &sqliteTransitStore{db: db}
}

func (s *sqliteTransitStore) Init(ctx context.Context) error {
	if s.db == nil {
		return errors.New("sqlite transit store requires db")
	}
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS transit_memories (
	id TEXT PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	key_name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	value TEXT NOT NULL DEFAULT '',
	base64 INTEGER NOT NULL DEFAULT 0,
	embed INTEGER NOT NULL DEFAULT 1,
	embed_source TEXT NOT NULL DEFAULT 'value',
	version INTEGER NOT NULL DEFAULT 1,
	created_by INTEGER NOT NULL,
	updated_by INTEGER NOT NULL,
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	UNIQUE(tenant_id, key_name)
);
CREATE INDEX IF NOT EXISTS transit_memories_tenant_key_prefix_idx ON transit_memories(tenant_id, key_name);
CREATE INDEX IF NOT EXISTS transit_memories_tenant_updated_idx ON transit_memories(tenant_id, updated_at DESC);
`)
	return err
}

func (s *sqliteTransitStore) Create(ctx context.Context, tenantID, actorID int64, items []transit.CreateMemoryItem) ([]transit.Record, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer rollbackQuietly(tx)

	now := time.Now().UTC()
	out := make([]transit.Record, 0, len(items))
	for _, item := range items {
		record := transit.Record{
			ID:          uuid.NewString(),
			TenantID:    tenantID,
			KeyName:     item.KeyName,
			Description: item.Description,
			Value:       item.Value,
			Base64:      item.Base64 != nil && *item.Base64,
			Embed:       item.Embed == nil || *item.Embed,
			EmbedSource: transit.NormalizeEmbedSource(item.EmbedSource),
			Version:     1,
			CreatedBy:   actorID,
			UpdatedBy:   actorID,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO transit_memories(id, tenant_id, key_name, description, value, base64, embed, embed_source, version, created_by, updated_by, created_at, updated_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`, record.ID, record.TenantID, record.KeyName, record.Description, record.Value, record.Base64, record.Embed, record.EmbedSource, record.Version, record.CreatedBy, record.UpdatedBy, record.CreatedAt, record.UpdatedAt); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "constraint") {
				return nil, persist.ErrRevisionConflict
			}
			return nil, err
		}
		out = append(out, record)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *sqliteTransitStore) Get(ctx context.Context, tenantID int64, keys []string) ([]transit.Record, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	out := make([]transit.Record, 0, len(keys))
	for _, key := range keys {
		row := s.db.QueryRowContext(ctx, sqliteTransitSelectSQL+` WHERE tenant_id = ? AND key_name = ?`, tenantID, strings.TrimSpace(key))
		record, err := scanSQLiteTransitRecord(row)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, nil
}

func (s *sqliteTransitStore) Update(ctx context.Context, tenantID, actorID int64, req transit.UpdateMemoryRequest) (transit.Record, error) {
	if err := s.Init(ctx); err != nil {
		return transit.Record{}, err
	}
	// Check and advance the version in the same write. An optional field
	// left unset must retain its value at write time.
	var source *string
	if strings.TrimSpace(req.EmbedSource) != "" {
		source = new(transit.NormalizeEmbedSource(req.EmbedSource))
	}
	row := s.db.QueryRowContext(ctx, `
UPDATE transit_memories
SET value = ?, base64 = COALESCE(?, base64), embed = COALESCE(?, embed),
    embed_source = COALESCE(?, embed_source), updated_by = ?, updated_at = ?, version = version + 1
WHERE tenant_id = ? AND key_name = ? AND (? <= 0 OR version = ?)
RETURNING id, tenant_id, key_name, description, value, base64, embed, embed_source, version, created_by, updated_by, created_at, updated_at
`, req.Value, req.Base64, req.Embed, source, actorID, time.Now().UTC(), tenantID, req.KeyName, req.IfVersion, req.IfVersion)
	record, err := scanSQLiteTransitRecord(row)
	if !errors.Is(err, sql.ErrNoRows) {
		return record, err
	}
	if req.IfVersion > 0 {
		var found bool
		err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM transit_memories WHERE tenant_id = ? AND key_name = ?)`, tenantID, req.KeyName).Scan(&found)
		if err != nil {
			return transit.Record{}, err
		}
		if found {
			return transit.Record{}, persist.ErrRevisionConflict
		}
	}
	return transit.Record{}, transit.NotFoundError(req.KeyName)
}

func (s *sqliteTransitStore) Delete(ctx context.Context, tenantID int64, keys []string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuietly(tx)
	for _, key := range keys {
		if _, err := tx.ExecContext(ctx, `DELETE FROM transit_memories WHERE tenant_id = ? AND key_name = ?`, tenantID, strings.TrimSpace(key)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *sqliteTransitStore) ListKeys(ctx context.Context, tenantID int64, req transit.ListRequest) ([]transit.Metadata, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT key_name, description, base64, embed, embed_source, version, created_at, updated_at
FROM transit_memories
WHERE tenant_id = ? AND instr(key_name, ?) = 1
ORDER BY key_name ASC
LIMIT ?`, tenantID, req.Prefix, normalizeTransitLimit(req.Limit))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanSQLiteTransitMetadata(rows)
}

func (s *sqliteTransitStore) ListRecent(ctx context.Context, tenantID int64, req transit.ListRequest) ([]transit.Metadata, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT key_name, description, base64, embed, embed_source, version, created_at, updated_at
FROM transit_memories
WHERE tenant_id = ? AND instr(key_name, ?) = 1
ORDER BY updated_at DESC, key_name ASC
LIMIT ?`, tenantID, req.Prefix, normalizeTransitLimit(req.Limit))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanSQLiteTransitMetadata(rows)
}

func (s *sqliteTransitStore) SearchText(ctx context.Context, tenantID int64, req transit.SearchRequest) ([]transit.SearchCandidate, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	query := strings.ToLower(strings.TrimSpace(req.Query))
	rows, err := s.db.QueryContext(ctx, sqliteTransitSelectSQL+`
WHERE tenant_id = ?
  AND instr(key_name, ?) = 1
ORDER BY updated_at DESC
LIMIT ?`, tenantID, req.Prefix, normalizeTransitLimit(req.Limit)*10)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]transit.SearchCandidate, 0)
	for rows.Next() {
		record, err := scanSQLiteTransitRecord(rows)
		if err != nil {
			return nil, err
		}
		if !transitMatchesTimeFilter(record, req) {
			continue
		}
		text := strings.ToLower(record.Description + "\n" + record.Value)
		score := 1.0
		if query != "" {
			score = 0
			for _, term := range strings.Fields(query) {
				score += float64(strings.Count(text, term))
			}
		}
		if score <= 0 {
			continue
		}
		out = append(out, transit.SearchCandidate{Record: record, Score: score, Snippet: truncateSnippet(record.Value)})
		if len(out) >= normalizeTransitLimit(req.Limit) {
			break
		}
	}
	return out, rows.Err()
}

const sqliteTransitSelectSQL = `
SELECT id, tenant_id, key_name, description, value, base64, embed, embed_source, version, created_by, updated_by, created_at, updated_at
FROM transit_memories`

func scanSQLiteTransitRecord(row interface{ Scan(dest ...any) error }) (transit.Record, error) {
	var record transit.Record
	if err := row.Scan(
		&record.ID,
		&record.TenantID,
		&record.KeyName,
		&record.Description,
		&record.Value,
		&record.Base64,
		&record.Embed,
		&record.EmbedSource,
		&record.Version,
		&record.CreatedBy,
		&record.UpdatedBy,
		&record.CreatedAt,
		&record.UpdatedAt,
	); err != nil {
		return transit.Record{}, err
	}
	return record, nil
}

func scanSQLiteTransitMetadata(rows *sql.Rows) ([]transit.Metadata, error) {
	out := []transit.Metadata{}
	for rows.Next() {
		var metadata transit.Metadata
		if err := rows.Scan(
			&metadata.KeyName,
			&metadata.Description,
			&metadata.Base64,
			&metadata.Embed,
			&metadata.EmbedSource,
			&metadata.Version,
			&metadata.CreatedAt,
			&metadata.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, metadata)
	}
	return out, rows.Err()
}

func normalizeTransitLimit(limit int) int {
	if limit <= 0 {
		return 100
	}
	return limit
}
