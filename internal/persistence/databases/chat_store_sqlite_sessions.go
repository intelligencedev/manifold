package databases

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"

	"manifold/internal/persistence"
)

func (s *sqliteChatStore) EnsureSession(ctx context.Context, userID *int64, id string, name string) (persistence.ChatSession, error) {
	return s.EnsureSessionKind(ctx, userID, id, name, persistence.ChatSessionKindChat)
}

func (s *sqliteChatStore) EnsureSessionKind(ctx context.Context, userID *int64, id string, name string, kind string) (persistence.ChatSession, error) {
	if strings.TrimSpace(id) == "" {
		return persistence.ChatSession{}, errors.New("id required")
	}
	if strings.TrimSpace(name) == "" {
		name = "New Chat"
	}
	kind = normalizeSessionKind(kind)
	if err := s.Init(ctx); err != nil {
		return persistence.ChatSession{}, err
	}
	var uid any
	if userID != nil {
		uid = *userID
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO chat_sessions(id, user_id, name, kind) VALUES(?, ?, ?, ?)`, id, uid, name, kind)
	if err != nil {
		return persistence.ChatSession{}, err
	}
	return s.GetSession(ctx, userID, id)
}

func (s *sqliteChatStore) ListSessions(ctx context.Context, userID *int64) ([]persistence.ChatSession, error) {
	return s.ListSessionsByKind(ctx, userID, persistence.ChatSessionKindChat)
}

func (s *sqliteChatStore) ListSessionsByKind(ctx context.Context, userID *int64, kind string) ([]persistence.ChatSession, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	kind = normalizeSessionKind(kind)
	query := `SELECT id, name, kind, user_id, created_at, updated_at, last_message_preview,
		(SELECT COUNT(*) FROM chat_messages m WHERE m.session_id = chat_sessions.id) AS message_count,
		model, summary, summarized_count, project_id, memory_enabled, evolving_memory_enabled, belief_memory_enabled, zero_mem_enabled, active_specialist, active_team, pinned
		FROM chat_sessions WHERE kind = ?`
	args := []any{kind}
	if userID != nil {
		query += ` AND user_id = ?`
		args = append(args, *userID)
	}
	query += ` ORDER BY pinned DESC, updated_at DESC, created_at DESC`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []persistence.ChatSession{}
	for rows.Next() {
		session, err := scanSQLiteChatSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, session)
	}
	return out, rows.Err()
}

func (s *sqliteChatStore) GetSession(ctx context.Context, userID *int64, id string) (persistence.ChatSession, error) {
	if err := s.Init(ctx); err != nil {
		return persistence.ChatSession{}, err
	}
	query := `SELECT id, name, kind, user_id, created_at, updated_at, last_message_preview,
		(SELECT COUNT(*) FROM chat_messages m WHERE m.session_id = chat_sessions.id) AS message_count,
		model, summary, summarized_count, project_id, memory_enabled, evolving_memory_enabled, belief_memory_enabled, zero_mem_enabled, active_specialist, active_team, pinned
		FROM chat_sessions WHERE id = ?`
	args := []any{id}
	if userID != nil {
		query += ` AND user_id = ?`
		args = append(args, *userID)
	}
	row := s.db.QueryRowContext(ctx, query, args...)
	session, err := scanSQLiteChatSession(row)
	if err == nil {
		return session, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return persistence.ChatSession{}, err
	}
	if userID == nil {
		return persistence.ChatSession{}, persistence.ErrNotFound
	}
	owner, ownerErr := s.lookupSessionOwner(ctx, id)
	if ownerErr != nil {
		return persistence.ChatSession{}, ownerErr
	}
	if !hasAccess(userID, owner) {
		return persistence.ChatSession{}, persistence.ErrForbidden
	}
	return persistence.ChatSession{}, persistence.ErrNotFound
}

func (s *sqliteChatStore) CreateSession(ctx context.Context, userID *int64, name string) (persistence.ChatSession, error) {
	return s.CreateSessionKind(ctx, userID, name, persistence.ChatSessionKindChat)
}

func (s *sqliteChatStore) CreateSessionKind(ctx context.Context, userID *int64, name string, kind string) (persistence.ChatSession, error) {
	if strings.TrimSpace(name) == "" {
		name = "New Chat"
	}
	return s.EnsureSessionKind(ctx, userID, uuid.NewString(), name, kind)
}

func (s *sqliteChatStore) RenameSession(ctx context.Context, userID *int64, id, name string) (persistence.ChatSession, error) {
	if strings.TrimSpace(name) == "" {
		return persistence.ChatSession{}, errors.New("name required")
	}
	return s.updateSessionReturning(ctx, userID, id, `name = ?, updated_at = CURRENT_TIMESTAMP`, name)
}

func (s *sqliteChatStore) SetSessionProject(ctx context.Context, userID *int64, id, projectID string) (persistence.ChatSession, error) {
	return s.updateSessionReturning(ctx, userID, id, `project_id = ?, updated_at = CURRENT_TIMESTAMP`, strings.TrimSpace(projectID))
}

func (s *sqliteChatStore) SetSessionMemorySettings(ctx context.Context, userID *int64, id string, memoryEnabled bool, evolvingMemoryEnabled bool, beliefMemoryEnabled bool, zeroMemEnabled bool) (persistence.ChatSession, error) {
	return s.updateSessionReturning(ctx, userID, id, `memory_enabled = ?, evolving_memory_enabled = ?, belief_memory_enabled = ?, zero_mem_enabled = ?, updated_at = CURRENT_TIMESTAMP`, memoryEnabled, evolvingMemoryEnabled, beliefMemoryEnabled, zeroMemEnabled)
}

func (s *sqliteChatStore) SetSessionActiveTarget(ctx context.Context, userID *int64, id string, activeSpecialist string, activeTeam string) (persistence.ChatSession, error) {
	return s.updateSessionReturning(ctx, userID, id, `active_specialist = ?, active_team = ?`, strings.TrimSpace(activeSpecialist), strings.TrimSpace(activeTeam))
}

func (s *sqliteChatStore) SetSessionPinned(ctx context.Context, userID *int64, id string, pinned bool) (persistence.ChatSession, error) {
	return s.updateSessionReturning(ctx, userID, id, `pinned = ?`, pinned)
}

func (s *sqliteChatStore) DeleteSession(ctx context.Context, userID *int64, id string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	query := `DELETE FROM chat_sessions WHERE id = ?`
	args := []any{id}
	if userID != nil {
		query += ` AND user_id = ?`
		args = append(args, *userID)
	}
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected > 0 {
		return nil
	}
	if userID == nil {
		return persistence.ErrNotFound
	}
	owner, ownerErr := s.lookupSessionOwner(ctx, id)
	if ownerErr != nil {
		return ownerErr
	}
	if !hasAccess(userID, owner) {
		return persistence.ErrForbidden
	}
	return persistence.ErrNotFound
}

func (s *sqliteChatStore) UpdateSummary(ctx context.Context, userID *int64, sessionID string, summary string, summarizedCount int) error {
	if err := s.updateSession(ctx, userID, sessionID, `summary = ?, summarized_count = ?, updated_at = CURRENT_TIMESTAMP`, summary, summarizedCount); err != nil {
		return err
	}
	return nil
}

func (s *sqliteChatStore) updateSessionReturning(ctx context.Context, userID *int64, id, assignments string, args ...any) (persistence.ChatSession, error) {
	if err := s.updateSession(ctx, userID, id, assignments, args...); err != nil {
		return persistence.ChatSession{}, err
	}
	return s.GetSession(ctx, userID, id)
}

func (s *sqliteChatStore) updateSession(ctx context.Context, userID *int64, id, assignments string, args ...any) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	query := `UPDATE chat_sessions SET ` + assignments + ` WHERE id = ?`
	args = append(args, id)
	if userID != nil {
		query += ` AND user_id = ?`
		args = append(args, *userID)
	}
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected > 0 {
		return nil
	}
	if userID == nil {
		return persistence.ErrNotFound
	}
	owner, ownerErr := s.lookupSessionOwner(ctx, id)
	if ownerErr != nil {
		return ownerErr
	}
	if !hasAccess(userID, owner) {
		return persistence.ErrForbidden
	}
	return persistence.ErrNotFound
}

func (s *sqliteChatStore) lookupSessionOwner(ctx context.Context, id string) (*int64, error) {
	var owner sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT user_id FROM chat_sessions WHERE id = ?`, id).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, persistence.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !owner.Valid {
		return nil, nil
	}
	v := owner.Int64
	return &v, nil
}

func sqliteUpdateSessionTx(ctx context.Context, tx *sql.Tx, userID *int64, sessionID string, assignments string, args ...any) error {
	query := `UPDATE chat_sessions SET ` + assignments + ` WHERE id = ?`
	args = append(args, sessionID)
	if userID != nil {
		query += ` AND user_id = ?`
		args = append(args, *userID)
	}
	_, err := tx.ExecContext(ctx, query, args...)
	return err
}

func scanSQLiteChatSession(row interface {
	Scan(dest ...any) error
}) (persistence.ChatSession, error) {
	var session persistence.ChatSession
	var owner sql.NullInt64
	var createdAt sqliteTime
	var updatedAt sqliteTime
	if err := row.Scan(&session.ID, &session.Name, &session.Kind, &owner, &createdAt, &updatedAt, &session.LastMessagePreview, &session.MessageCount, &session.Model, &session.Summary, &session.SummarizedCount, &session.ProjectID, &session.MemoryEnabled, &session.EvolvingMemoryEnabled, &session.BeliefMemoryEnabled, &session.ZeroMemEnabled, &session.ActiveSpecialist, &session.ActiveTeam, &session.Pinned); err != nil {
		return persistence.ChatSession{}, err
	}
	session.CreatedAt = createdAt.Time
	session.UpdatedAt = updatedAt.Time
	if session.Kind == "" {
		session.Kind = persistence.ChatSessionKindChat
	}
	if owner.Valid {
		v := owner.Int64
		session.UserID = &v
	}
	return session, nil
}
