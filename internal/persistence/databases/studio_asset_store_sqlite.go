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

type sqliteStudioAssetStore struct {
	db *sql.DB
}

// NewSQLiteStudioAssetStore returns a SQLite-backed Studio asset store.
func NewSQLiteStudioAssetStore(db *sql.DB) persist.StudioAssetStore {
	return &sqliteStudioAssetStore{db: db}
}

func (s *sqliteStudioAssetStore) Init(ctx context.Context) error {
	if s.db == nil {
		return errors.New("sqlite studio asset store requires db")
	}
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS studio_assets (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	asset_id TEXT NOT NULL,
	user_id INTEGER NOT NULL DEFAULT 0,
	project_id TEXT NOT NULL,
	sha256 TEXT NOT NULL,
	extension TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL,
	mime TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '',
	bytes INTEGER NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	sample_rate INTEGER NOT NULL DEFAULT 0,
	channels INTEGER NOT NULL DEFAULT 0,
	provenance TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(provenance)),
	created_at DATETIME NOT NULL,
	UNIQUE(user_id, project_id, asset_id)
);
CREATE INDEX IF NOT EXISTS idx_studio_assets_sha
	ON studio_assets(user_id, project_id, sha256);
`)
	return err
}

const studioAssetColumns = `asset_id, user_id, project_id, sha256, extension, kind, mime, name,
	bytes, duration_ms, sample_rate, channels, provenance, created_at`

func scanStudioAsset(row interface{ Scan(...any) error }) (persist.StudioAsset, error) {
	var asset persist.StudioAsset
	var provenance string
	err := row.Scan(
		&asset.ID, &asset.UserID, &asset.ProjectID, &asset.SHA256, &asset.Extension,
		&asset.Kind, &asset.MIME, &asset.Name, &asset.Bytes,
		&asset.DurationMS, &asset.SampleRate, &asset.Channels,
		&provenance, &asset.CreatedAt,
	)
	if err != nil {
		return persist.StudioAsset{}, err
	}
	if provenance != "" && provenance != "{}" {
		asset.Provenance = json.RawMessage(provenance)
	}
	return asset, nil
}

func (s *sqliteStudioAssetStore) ListAssets(ctx context.Context, userID int64, projectID string) ([]persist.StudioAsset, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+studioAssetColumns+` FROM studio_assets
		 WHERE user_id = ? AND project_id = ? ORDER BY created_at DESC, asset_id`,
		userID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []persist.StudioAsset{}
	for rows.Next() {
		asset, err := scanStudioAsset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, asset)
	}
	return out, rows.Err()
}

func (s *sqliteStudioAssetStore) GetAsset(ctx context.Context, userID int64, projectID, assetID string) (persist.StudioAsset, bool, error) {
	if err := s.Init(ctx); err != nil {
		return persist.StudioAsset{}, false, err
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT `+studioAssetColumns+` FROM studio_assets
		 WHERE user_id = ? AND project_id = ? AND asset_id = ?`,
		userID, projectID, assetID)

	asset, err := scanStudioAsset(row)
	if errors.Is(err, sql.ErrNoRows) {
		return persist.StudioAsset{}, false, nil
	}
	if err != nil {
		return persist.StudioAsset{}, false, err
	}
	return asset, true, nil
}

func (s *sqliteStudioAssetStore) GetAssetBySHA(ctx context.Context, userID int64, projectID, sha string) (persist.StudioAsset, bool, error) {
	if err := s.Init(ctx); err != nil {
		return persist.StudioAsset{}, false, err
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT `+studioAssetColumns+` FROM studio_assets
		 WHERE user_id = ? AND project_id = ? AND sha256 = ? ORDER BY created_at LIMIT 1`,
		userID, projectID, sha)

	asset, err := scanStudioAsset(row)
	if errors.Is(err, sql.ErrNoRows) {
		return persist.StudioAsset{}, false, nil
	}
	if err != nil {
		return persist.StudioAsset{}, false, err
	}
	return asset, true, nil
}

func (s *sqliteStudioAssetStore) CreateAsset(ctx context.Context, asset persist.StudioAsset) (persist.StudioAsset, error) {
	if err := s.Init(ctx); err != nil {
		return persist.StudioAsset{}, err
	}
	if asset.CreatedAt.IsZero() {
		asset.CreatedAt = time.Now().UTC()
	}
	provenance := "{}"
	if len(asset.Provenance) > 0 {
		provenance = string(asset.Provenance)
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO studio_assets (`+studioAssetColumns+`)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		asset.ID, asset.UserID, asset.ProjectID, asset.SHA256, asset.Extension,
		asset.Kind, asset.MIME, asset.Name, asset.Bytes,
		asset.DurationMS, asset.SampleRate, asset.Channels,
		provenance, asset.CreatedAt)
	if err != nil {
		return persist.StudioAsset{}, fmt.Errorf("create studio asset: %w", err)
	}
	return asset, nil
}

func (s *sqliteStudioAssetStore) DeleteAsset(ctx context.Context, userID int64, projectID, assetID string) (persist.StudioAsset, bool, error) {
	asset, found, err := s.GetAsset(ctx, userID, projectID, assetID)
	if err != nil || !found {
		return persist.StudioAsset{}, false, err
	}
	_, err = s.db.ExecContext(ctx,
		`DELETE FROM studio_assets WHERE user_id = ? AND project_id = ? AND asset_id = ?`,
		userID, projectID, assetID)
	if err != nil {
		return persist.StudioAsset{}, false, err
	}
	return asset, true, nil
}

func (s *sqliteStudioAssetStore) CountAssetsBySHA(ctx context.Context, userID int64, projectID, sha string) (int, error) {
	if err := s.Init(ctx); err != nil {
		return 0, err
	}
	var count int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM studio_assets WHERE user_id = ? AND project_id = ? AND sha256 = ?`,
		userID, projectID, sha).Scan(&count)
	return count, err
}
