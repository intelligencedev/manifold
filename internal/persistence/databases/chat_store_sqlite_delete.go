package databases

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"manifold/internal/persistence"
)

func (s *sqliteChatStore) DeleteMessage(ctx context.Context, userID *int64, sessionID string, messageID string) error {
	return s.DeleteMessageWithRelated(ctx, userID, sessionID, messageID, nil, false)
}

func (s *sqliteChatStore) DeleteMessagesAfter(ctx context.Context, userID *int64, sessionID string, messageID string, inclusive bool) error {
	return s.DeleteMessagesAfterWithRelated(ctx, persistence.ChatDeleteAfterRequest{UserID: userID, SessionID: sessionID, MessageID: messageID, Inclusive: inclusive})
}

func (s *sqliteChatStore) DeleteMessageWithRelated(ctx context.Context, userID *int64, sessionID string, messageID string, relatedMessageIDs []string, resetSummary bool) error {
	if strings.TrimSpace(messageID) == "" {
		return persistence.ErrNotFound
	}
	if _, err := s.GetSession(ctx, userID, sessionID); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuietly(tx)
	boundary, err := lockSQLiteSummaryBoundary(ctx, tx, sessionID)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM chat_messages WHERE session_id = ? AND id = ?`, sessionID, messageID)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return persistence.ErrNotFound
	}
	if err := sqliteDeleteRelatedMessages(ctx, tx, sessionID, relatedMessageIDs); err != nil {
		return err
	}
	changed, err := boundary.sqliteChanged(ctx, tx, sessionID)
	if err != nil {
		return err
	}
	if err := s.finalizeSQLiteChatDeleteTx(ctx, tx, userID, sessionID, resetSummary || changed); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *sqliteChatStore) DeleteMessagesAfterWithRelated(ctx context.Context, req persistence.ChatDeleteAfterRequest) error {
	if strings.TrimSpace(req.MessageID) == "" {
		return persistence.ErrNotFound
	}
	if _, err := s.GetSession(ctx, req.UserID, req.SessionID); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuietly(tx)
	boundary, err := lockSQLiteSummaryBoundary(ctx, tx, req.SessionID)
	if err != nil {
		return err
	}
	if err := sqliteDeleteMessagesAfter(ctx, tx, req.SessionID, req.MessageID, req.Inclusive); err != nil {
		return err
	}
	if err := sqliteDeleteRelatedMessages(ctx, tx, req.SessionID, req.RelatedMessageIDs); err != nil {
		return err
	}
	changed, err := boundary.sqliteChanged(ctx, tx, req.SessionID)
	if err != nil {
		return err
	}
	if err := s.finalizeSQLiteChatDeleteTx(ctx, tx, req.UserID, req.SessionID, req.ResetSummary || changed); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *sqliteChatStore) finalizeSQLiteChatDeleteTx(ctx context.Context, tx *sql.Tx, userID *int64, sessionID string, resetSummary bool) error {
	if resetSummary {
		if err := sqliteUpdateSessionTx(ctx, tx, userID, sessionID, `summary = '', summarized_count = 0, updated_at = CURRENT_TIMESTAMP`); err != nil {
			return err
		}
	}
	var lastContent string
	err := tx.QueryRowContext(ctx, `SELECT content FROM chat_messages WHERE session_id = ? ORDER BY julianday(created_at) DESC, rowid DESC LIMIT 1`, sessionID).Scan(&lastContent)
	if errors.Is(err, sql.ErrNoRows) {
		lastContent = ""
	} else if err != nil {
		return err
	}
	return sqliteUpdateSessionTx(ctx, tx, userID, sessionID, `updated_at = CURRENT_TIMESTAMP, last_message_preview = ?`, snippetForPreview(lastContent))
}

func sqliteDeleteMessagesAfter(ctx context.Context, tx *sql.Tx, sessionID string, messageID string, inclusive bool) error {
	var targetCreated string
	err := tx.QueryRowContext(ctx, `SELECT created_at FROM chat_messages WHERE session_id = ? AND id = ?`, sessionID, messageID).Scan(&targetCreated)
	if errors.Is(err, sql.ErrNoRows) {
		return persistence.ErrNotFound
	}
	if err != nil {
		return err
	}
	cmp := ">"
	if inclusive {
		cmp = ">="
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM chat_messages
WHERE session_id = ?
AND (
	julianday(created_at) > julianday(?)
	OR (
		julianday(created_at) = julianday(?)
		AND rowid `+cmp+` (SELECT rowid FROM chat_messages WHERE session_id = ? AND id = ?)
	)
)`, sessionID, targetCreated, targetCreated, sessionID, messageID)
	return err
}

func sqliteDeleteRelatedMessages(ctx context.Context, tx *sql.Tx, sessionID string, relatedMessageIDs []string) error {
	for _, relatedID := range relatedMessageIDs {
		relatedID = strings.TrimSpace(relatedID)
		if relatedID == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM chat_messages WHERE session_id = ? AND id = ?`, sessionID, relatedID); err != nil {
			return err
		}
	}
	return nil
}
