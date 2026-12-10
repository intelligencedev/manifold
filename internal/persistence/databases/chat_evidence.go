package databases

import (
	"context"
	"manifold/internal/agent/memory"
	"manifold/internal/persistence"
)

func (s *sqliteChatStore) MemorySourceMessages(ctx context.Context, owner *int64, ids []string) ([]persistence.ChatMessage, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	clause, args := sqliteStringInClause(ids)
	args = append(args, owner)
	rows, err := s.db.QueryContext(ctx, `SELECT m.id,m.session_id,m.project_id,m.role,m.content FROM chat_messages m JOIN chat_sessions s ON s.id=m.session_id WHERE m.id IN (`+clause+`) AND NOT EXISTS (SELECT 1 FROM project_memory_events e WHERE e.source=m.id) AND NOT EXISTS (SELECT 1 FROM inspector_prompt_versions p WHERE p.answer=m.id AND p.version<>'') AND s.user_id IS ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []persistence.ChatMessage
	for rows.Next() {
		var msg persistence.ChatMessage
		if err := rows.Scan(&msg.ID, &msg.SessionID, &msg.ProjectID, &msg.Role, &msg.Content); err != nil {
			return nil, err
		}
		out = append(out, msg)
	}
	return out, rows.Err()
}
func (s *pgChatStore) MemorySourceMessages(ctx context.Context, owner *int64, ids []string) ([]persistence.ChatMessage, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	keys, err := parseUUIDStrings(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT m.id,m.session_id,m.project_id,m.role,m.content FROM chat_messages m JOIN chat_sessions s ON s.id=m.session_id WHERE m.id=ANY($1::uuid[]) AND s.user_id IS NOT DISTINCT FROM $2::bigint", keys, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []persistence.ChatMessage
	for rows.Next() {
		var msg persistence.ChatMessage
		if err := rows.Scan(&msg.ID, &msg.SessionID, &msg.ProjectID, &msg.Role, &msg.Content); err != nil {
			return nil, err
		}
		out = append(out, msg)
	}
	return out, rows.Err()
}

func (s *sqliteEvolvingMemoryStore) ProjectSourceExists(ctx context.Context, user int64, project string, e *memory.MemoryEntry) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM evolving_memories e JOIN chat_messages m ON m.session_id=e.session_id JOIN chat_sessions s ON s.id=m.session_id WHERE e.id=? AND e.user_id=? AND e.project_id=? AND e.scope='project' AND COALESCE(s.user_id,0)=e.user_id AND m.id=? AND m.project_id=e.project_id AND m.role='assistant')`, e.ID, user, project, e.StructuredFeedback.Source.AssistantID).Scan(&ok)
	return ok, err
}
func (s *pgEvolvingMemoryStore) ProjectSourceExists(ctx context.Context, user int64, project string, e *memory.MemoryEntry) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM evolving_memories e JOIN chat_messages m ON m.session_id::text=e.session_id JOIN chat_sessions s ON s.id=m.session_id WHERE e.id=$1 AND e.user_id=$2 AND e.project_id=$3 AND e.scope='project' AND COALESCE(s.user_id,0)=e.user_id AND m.id=$4 AND m.project_id=e.project_id AND m.role='assistant')`, e.ID, user, project, e.StructuredFeedback.Source.AssistantID).Scan(&ok)
	return ok, err
}
