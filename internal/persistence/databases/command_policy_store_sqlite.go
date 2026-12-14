package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"manifold/internal/config"
	persist "manifold/internal/persistence"
)

type sqliteCommandPolicyStore struct {
	db *sql.DB
}

func NewSQLiteCommandPolicyStore(db *sql.DB) persist.CommandPolicyStore {
	return &sqliteCommandPolicyStore{db: db}
}

func (s *sqliteCommandPolicyStore) Init(ctx context.Context) error {
	if s.db == nil {
		return errors.New("sqlite command policy store requires db")
	}
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS command_policy_rules (
	user_id INTEGER NOT NULL DEFAULT 0,
	id TEXT NOT NULL,
	decision TEXT NOT NULL,
	pattern TEXT NOT NULL DEFAULT '[]',
	contexts TEXT NOT NULL DEFAULT '[]',
	justification TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY(user_id, id),
	CHECK (json_valid(pattern)),
	CHECK (json_valid(contexts))
);
CREATE TABLE IF NOT EXISTS command_policy_session_overrides (
	user_id INTEGER NOT NULL DEFAULT 0,
	session_id TEXT NOT NULL,
	allow_all_commands INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY(user_id, session_id)
);
`)
	return err
}

func (s *sqliteCommandPolicyStore) ListRules(ctx context.Context, userID int64) ([]config.ExecCommandRule, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, decision, pattern, contexts, justification
FROM command_policy_rules
WHERE user_id = ?
ORDER BY id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []config.ExecCommandRule{}
	for rows.Next() {
		var rule config.ExecCommandRule
		var pattern, contexts string
		if err := rows.Scan(&rule.ID, &rule.Decision, &pattern, &contexts, &rule.Justification); err != nil {
			return nil, err
		}
		// Losing a damaged context list could apply a scoped permission
		// everywhere. Never publish a partial set of rules.
		if !decodeRuleTerms(pattern, &rule.Pattern) || len(rule.Pattern) == 0 || !decodeRuleTerms(contexts, &rule.Contexts) {
			return nil, errors.New("invalid stored command rule")
		}
		out = append(out, cloneStoredCommandRule(rule))
	}
	return out, rows.Err()
}

func decodeRuleTerms(raw string, terms *[]string) bool {
	if err := json.Unmarshal([]byte(raw), terms); err != nil || *terms == nil {
		return false
	}
	for _, term := range *terms {
		if strings.TrimSpace(term) == "" {
			return false
		}
	}
	return true
}

func (s *sqliteCommandPolicyStore) UpsertRule(ctx context.Context, userID int64, rule config.ExecCommandRule) (config.ExecCommandRule, error) {
	if err := s.Init(ctx); err != nil {
		return config.ExecCommandRule{}, err
	}
	rule = prepareStoredCommandRule(rule)
	if len(rule.Pattern) == 0 {
		return config.ExecCommandRule{}, errors.New("command pattern required")
	}
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
INSERT INTO command_policy_rules(user_id, id, decision, pattern, contexts, justification, created_at, updated_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(user_id, id) DO UPDATE SET
	decision = excluded.decision,
	pattern = excluded.pattern,
	contexts = excluded.contexts,
	justification = excluded.justification,
	updated_at = excluded.updated_at
`, userID, rule.ID, rule.Decision, encodeJSON(rule.Pattern, "[]"), encodeJSON(rule.Contexts, "[]"), rule.Justification, now, now)
	return cloneStoredCommandRule(rule), err
}

func (s *sqliteCommandPolicyStore) GetSessionOverride(ctx context.Context, userID int64, sessionID string) (persist.CommandPolicySessionOverride, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return persist.CommandPolicySessionOverride{}, false, nil
	}
	if err := s.Init(ctx); err != nil {
		return persist.CommandPolicySessionOverride{}, false, err
	}
	var override persist.CommandPolicySessionOverride
	err := s.db.QueryRowContext(ctx, `
SELECT user_id, session_id, allow_all_commands, created_at, updated_at
FROM command_policy_session_overrides
WHERE user_id = ? AND session_id = ?`, userID, sessionID).Scan(&override.UserID, &override.SessionID, &override.AllowAllCommands, &override.CreatedAt, &override.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return persist.CommandPolicySessionOverride{}, false, nil
	}
	if err != nil {
		return persist.CommandPolicySessionOverride{}, false, err
	}
	return override, true, nil
}

func (s *sqliteCommandPolicyStore) SetSessionAllowAll(ctx context.Context, userID int64, sessionID string, allow bool) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("session id required")
	}
	if !allow {
		return s.DeleteSessionOverride(ctx, userID, sessionID)
	}
	if err := s.Init(ctx); err != nil {
		return err
	}
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
INSERT INTO command_policy_session_overrides(user_id, session_id, allow_all_commands, created_at, updated_at)
VALUES(?, ?, 1, ?, ?)
ON CONFLICT(user_id, session_id) DO UPDATE SET
	allow_all_commands = 1,
	updated_at = excluded.updated_at
`, userID, sessionID, now, now)
	return err
}

func (s *sqliteCommandPolicyStore) DeleteSessionOverride(ctx context.Context, userID int64, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	if err := s.Init(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
DELETE FROM command_policy_session_overrides
WHERE user_id = ? AND session_id = ?`, userID, sessionID)
	return err
}
