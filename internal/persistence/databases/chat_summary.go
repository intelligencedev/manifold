package databases

import (
	"context"
	"database/sql"

	"errors"

	"manifold/internal/persistence"
)

var errSummaryHistoryChanged = errors.New("chat history or summary changed while compacting")

func (s *sqliteChatStore) CommitSummary(ctx context.Context, userID *int64, sessionID string, update persistence.ChatSummaryCommit) error {
	if _, err := s.GetSession(ctx, userID, sessionID); err != nil {
		return err
	}
	if update.Count <= 0 {
		return errSummaryHistoryChanged
	}
	query := `UPDATE chat_sessions SET summary = ?, summarized_count = ?, updated_at = CURRENT_TIMESTAMP
WHERE id = ? AND summary = ? AND summarized_count = ?
AND ? = (SELECT id FROM chat_messages WHERE session_id = chat_sessions.id
         ORDER BY julianday(created_at), rowid LIMIT 1 OFFSET ?)`
	args := []any{update.Summary, update.Count, sessionID, update.PreviousSummary, update.PreviousCount, update.LastCoveredID, update.Count - 1}
	if userID != nil {
		query += " AND user_id = ?"
		args = append(args, *userID)
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err == nil && affected == 0 {
		return errSummaryHistoryChanged
	}
	return err
}

type summaryBoundary struct {
	count int
	id    string
}

func lockSQLiteSummaryBoundary(ctx context.Context, tx *sql.Tx, sessionID string) (summaryBoundary, error) {
	var count int
	err := tx.QueryRowContext(ctx, `UPDATE chat_sessions SET summarized_count = summarized_count WHERE id = ? RETURNING summarized_count`, sessionID).Scan(&count)
	if err != nil {
		return summaryBoundary{}, err
	}
	boundary := summaryBoundary{count: count}
	boundary.id, err = boundary.sqliteID(ctx, tx, sessionID)
	return boundary, err
}

func (b summaryBoundary) sqliteChanged(ctx context.Context, tx *sql.Tx, sessionID string) (bool, error) {
	id, err := b.sqliteID(ctx, tx, sessionID)
	return b.count > 0 && (id == "" || id != b.id), err
}

func (b summaryBoundary) sqliteID(ctx context.Context, tx *sql.Tx, sessionID string) (string, error) {
	if b.count <= 0 {
		return "", nil
	}
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM chat_messages WHERE session_id = ?
ORDER BY julianday(created_at), rowid LIMIT 1 OFFSET ?`, sessionID, b.count-1).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return id, err
}
