package databases

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	persist "manifold/internal/persistence"
)

type sqliteUserPreferencesStore struct {
	db *sql.DB
}

func NewSQLiteUserPreferencesStore(db *sql.DB) persist.UserPreferencesStore {
	return &sqliteUserPreferencesStore{db: db}
}

func (s *sqliteUserPreferencesStore) Init(ctx context.Context) error {
	if s.db == nil {
		return errors.New("sqlite user preferences store requires db")
	}
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS user_preferences (
	user_id INTEGER PRIMARY KEY,
	active_project_id TEXT,
	updated_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_user_preferences_active_project
	ON user_preferences(active_project_id)
	WHERE active_project_id IS NOT NULL;
`)
	return err
}

func (s *sqliteUserPreferencesStore) Get(ctx context.Context, userID int64) (persist.UserPreferences, error) {
	if err := s.Init(ctx); err != nil {
		return persist.UserPreferences{}, err
	}
	var prefs persist.UserPreferences
	var activeProjectID sql.NullString
	err := s.db.QueryRowContext(ctx, `
SELECT user_id, active_project_id, updated_at
FROM user_preferences
WHERE user_id = ?`, userID).Scan(&prefs.UserID, &activeProjectID, &prefs.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return persist.UserPreferences{UserID: userID}, nil
	}
	if err != nil {
		return persist.UserPreferences{}, err
	}
	if activeProjectID.Valid {
		prefs.ActiveProjectID = activeProjectID.String
	}
	return prefs, nil
}

func (s *sqliteUserPreferencesStore) SetActiveProject(ctx context.Context, userID int64, projectID string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	var activeProjectID any
	if strings.TrimSpace(projectID) != "" {
		activeProjectID = strings.TrimSpace(projectID)
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO user_preferences(user_id, active_project_id, updated_at)
VALUES(?, ?, ?)
ON CONFLICT(user_id) DO UPDATE SET
	active_project_id = excluded.active_project_id,
	updated_at = excluded.updated_at
`, userID, activeProjectID, time.Now().UTC())
	return err
}
