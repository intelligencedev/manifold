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

// ProjectSourceExists reports whether a verified episode may still be reused.
// Memories outlive their chat, so a deleted chat keeps them available. While the
// chat exists, the reply that produced the episode must still be in it.
func (s *sqliteEvolvingMemoryStore) ProjectSourceExists(ctx context.Context, user int64, project string, e *memory.MemoryEntry) (bool, error) {
	var ok bool
	assistant := e.StructuredFeedback.Source.AssistantID
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM evolving_memories e
WHERE e.id=? AND e.user_id=? AND e.project_id=? AND e.scope='project' AND (
	(NOT EXISTS(SELECT 1 FROM chat_sessions WHERE id=e.session_id)
		AND json_extract(e.structured_feedback,'$.source.assistant_id')=?)
	OR EXISTS(SELECT 1 FROM chat_messages m JOIN chat_sessions s ON s.id=m.session_id
		WHERE m.session_id=e.session_id AND COALESCE(s.user_id,0)=e.user_id AND m.id=? AND m.project_id=e.project_id AND m.role='assistant')))`,
		e.ID, user, project, assistant, assistant).Scan(&ok)
	return ok, err
}
