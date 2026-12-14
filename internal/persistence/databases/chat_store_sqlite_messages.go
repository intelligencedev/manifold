package databases

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"manifold/internal/persistence"
)

type sqliteChatAppendRequest struct {
	UserID       *int64
	SessionID    string
	Messages     []persistence.ChatMessage
	Preview      string
	Model        string
	SkipExisting bool
}

func (s *sqliteChatStore) ListMessages(ctx context.Context, userID *int64, sessionID string, limit int) ([]persistence.ChatMessage, error) {
	if _, err := s.GetSession(ctx, userID, sessionID); err != nil {
		return nil, err
	}
	query := `SELECT id, session_id, project_id, role, content, created_at, duration_ms FROM chat_messages WHERE session_id = ? ORDER BY julianday(created_at) ASC, rowid ASC`
	args := []any{sessionID}
	if limit > 0 {
		query = `SELECT id, session_id, project_id, role, content, created_at, duration_ms FROM (
			SELECT id, session_id, project_id, role, content, created_at, duration_ms, rowid AS sort_rowid
			FROM chat_messages
			WHERE session_id = ?
			ORDER BY julianday(created_at) DESC, rowid DESC
			LIMIT ?
		) ORDER BY julianday(created_at) ASC, sort_rowid ASC`
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []persistence.ChatMessage{}
	for rows.Next() {
		var msg persistence.ChatMessage
		var createdAt sqliteTime
		var duration sql.NullInt64
		if err := rows.Scan(&msg.ID, &msg.SessionID, &msg.ProjectID, &msg.Role, &msg.Content, &createdAt, &duration); err != nil {
			return nil, err
		}
		msg.CreatedAt = createdAt.Time
		msg.DurationMs = int64PtrFromNull(duration)
		out = append(out, msg)
	}
	return out, rows.Err()
}

func (s *sqliteChatStore) ListMessagesBefore(ctx context.Context, userID *int64, sessionID string, beforeID string, limit int) ([]persistence.ChatMessage, error) {
	if _, err := s.GetSession(ctx, userID, sessionID); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 100
	}
	query := `SELECT id, session_id, project_id, role, content, created_at, duration_ms FROM (
		SELECT m.id, m.session_id, m.project_id, m.role, m.content, m.created_at, m.duration_ms, m.rowid AS sort_rowid
		FROM chat_messages m
		JOIN chat_messages cursor ON cursor.session_id = ? AND cursor.id = ?
		WHERE m.session_id = ?
			AND julianday(m.created_at) <= julianday(cursor.created_at)
			AND (julianday(m.created_at) < julianday(cursor.created_at)
				OR (julianday(m.created_at) = julianday(cursor.created_at) AND m.rowid < cursor.rowid))
		ORDER BY julianday(m.created_at) DESC, m.rowid DESC
		LIMIT ?
	) ORDER BY julianday(created_at) ASC, sort_rowid ASC`
	rows, err := s.db.QueryContext(ctx, query, sessionID, beforeID, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []persistence.ChatMessage{}
	for rows.Next() {
		var msg persistence.ChatMessage
		var createdAt sqliteTime
		var duration sql.NullInt64
		if err := rows.Scan(&msg.ID, &msg.SessionID, &msg.ProjectID, &msg.Role, &msg.Content, &createdAt, &duration); err != nil {
			return nil, err
		}
		msg.CreatedAt = createdAt.Time
		msg.DurationMs = int64PtrFromNull(duration)
		out = append(out, msg)
	}
	return out, rows.Err()
}

func (s *sqliteChatStore) AppendMessages(ctx context.Context, userID *int64, sessionID string, messages []persistence.ChatMessage, preview string, model string) error {
	return s.appendMessages(ctx, sqliteChatAppendRequest{UserID: userID, SessionID: sessionID, Messages: messages, Preview: preview, Model: model})
}

func (s *sqliteChatStore) AppendMessagesOnce(ctx context.Context, userID *int64, sessionID string, messages []persistence.ChatMessage, preview string, model string) error {
	return s.appendMessages(ctx, sqliteChatAppendRequest{UserID: userID, SessionID: sessionID, Messages: messages, Preview: preview, Model: model, SkipExisting: true})
}

func (s *sqliteChatStore) appendMessages(ctx context.Context, req sqliteChatAppendRequest) error {
	if len(req.Messages) == 0 {
		return nil
	}
	if _, err := s.GetSession(ctx, req.UserID, req.SessionID); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuietly(tx)
	inserted := false
	for _, message := range req.Messages {
		id := strings.TrimSpace(message.ID)
		if id == "" {
			id = uuid.NewString()
		}
		createdAt := message.CreatedAt
		if createdAt.IsZero() {
			createdAt = time.Now().UTC()
		}
		stmt := `INSERT INTO chat_messages(id, session_id, project_id, role, content, created_at, duration_ms) VALUES(?, ?, ?, ?, ?, ?, ?)`
		if req.SkipExisting {
			stmt += " ON CONFLICT(id) DO NOTHING"
		}
		res, err := tx.ExecContext(ctx, stmt, id, req.SessionID, message.ProjectID, message.Role, message.Content, sqliteTime{Time: createdAt}, nullableInt64Value(message.DurationMs))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		inserted = true
		if message.Role == "assistant" && message.ProjectEvidence != nil {
			// Empty marker distinguishes an observed empty request from pre-inspector history.
			if _, err := tx.ExecContext(ctx, "INSERT INTO inspector_prompt_versions VALUES(?,?,?,?)", id, "", "", ""); err != nil {
				return err
			}
			for _, p := range message.ProjectEvidence {
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO inspector_prompt_versions VALUES(?,?,?,CASE WHEN EXISTS(SELECT 1 FROM project_memory_events WHERE source=? AND project=? AND owner IS (SELECT user_id FROM chat_sessions WHERE id=?) AND kind IN ('project fact','correction')) THEN ? ELSE '' END)`, id, p.Version, p.Reason, p.Version, message.ProjectID, req.SessionID, p.Excerpt); err != nil {
					return err
				}
			}
		} else if message.Role == "user" && message.ProjectID != "" {
			if err := recordProjectMemory(ctx, tx, id, req.SessionID, message.ProjectID, message.Content, createdAt); err != nil {
				return err
			}
			if s.shadowFeedback.Load() {
				if err := enqueueFeedback(ctx, tx, id, req.SessionID, message.ProjectID, createdAt); err != nil {
					return err
				}
			}
		}
	}
	if !inserted {
		return tx.Commit()
	}
	model := strings.TrimSpace(req.Model)
	if _, err := tx.ExecContext(ctx, `
UPDATE chat_sessions
SET updated_at = CURRENT_TIMESTAMP,
	last_message_preview = ?,
	model = CASE WHEN ? = '' THEN model ELSE ? END
WHERE id = ?`, req.Preview, model, model, req.SessionID); err != nil {
		return err
	}
	return tx.Commit()
}

// precedingUserID is called after the session access check.
func (s *sqliteChatStore) precedingUserID(ctx context.Context, sessionID, assistantID string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `
SELECT m.id FROM chat_messages cursor
JOIN chat_messages m ON m.session_id = cursor.session_id
WHERE cursor.session_id = ?1 AND cursor.id = ?2 AND lower(trim(m.role)) = 'user'
  AND julianday(m.created_at) <= julianday(cursor.created_at)
  AND (julianday(m.created_at), m.rowid) < (julianday(cursor.created_at), cursor.rowid)
ORDER BY julianday(m.created_at) DESC, m.rowid DESC LIMIT 1`, sessionID, assistantID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}
