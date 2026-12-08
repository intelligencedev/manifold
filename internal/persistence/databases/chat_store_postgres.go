package databases

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"manifold/internal/persistence"
)

// NewPostgresChatStore returns a Postgres-backed chat history store.
func NewPostgresChatStore(pool *pgxpool.Pool) persistence.ChatStore {
	return &pgChatStore{pool: pool}
}

type pgChatStore struct {
	pool *pgxpool.Pool
}

func (s *pgChatStore) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

func (s *pgChatStore) Init(ctx context.Context) error {
	if s.pool == nil {
		return errors.New("postgres chat store requires pool")
	}
	_, err := s.pool.Exec(ctx, `
CREATE TABLE IF NOT EXISTS chat_sessions (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT 'chat',
    user_id BIGINT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_message_preview TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL DEFAULT '',
    summarized_count INTEGER NOT NULL DEFAULT 0,
    project_id TEXT NOT NULL DEFAULT '',
    memory_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    evolving_memory_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    belief_memory_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    zero_mem_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    active_specialist TEXT NOT NULL DEFAULT '',
    active_team TEXT NOT NULL DEFAULT '',
    pinned BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE TABLE IF NOT EXISTS chat_messages (
    id UUID PRIMARY KEY,
    session_id UUID NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
    role TEXT NOT NULL,
    content TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    duration_ms BIGINT NULL
);

ALTER TABLE chat_messages ADD COLUMN IF NOT EXISTS project_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS chat_messages_session_created_idx ON chat_messages(session_id, created_at);
CREATE INDEX IF NOT EXISTS chat_messages_previous_user_idx ON chat_messages(session_id, created_at, id) WHERE lower(btrim(role)) = 'user';

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS summary TEXT NOT NULL DEFAULT '';

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS summarized_count INTEGER NOT NULL DEFAULT 0;

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS user_id BIGINT;

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'chat';

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS project_id TEXT NOT NULL DEFAULT '';

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS memory_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS evolving_memory_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS belief_memory_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS zero_mem_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS active_specialist TEXT NOT NULL DEFAULT '';

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS active_team TEXT NOT NULL DEFAULT '';

ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS pinned BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_messages
    ADD COLUMN IF NOT EXISTS duration_ms BIGINT NULL;

ALTER TABLE chat_sessions
    ALTER COLUMN memory_enabled SET DEFAULT FALSE;

ALTER TABLE chat_sessions
    ALTER COLUMN evolving_memory_enabled SET DEFAULT FALSE;

UPDATE chat_sessions
SET memory_enabled = evolving_memory_enabled AND belief_memory_enabled;

ALTER TABLE chat_sessions
    ALTER COLUMN belief_memory_enabled SET DEFAULT FALSE;

UPDATE chat_sessions
SET evolving_memory_enabled = memory_enabled,
    belief_memory_enabled = memory_enabled;

CREATE INDEX IF NOT EXISTS chat_sessions_user_updated_idx ON chat_sessions(user_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS chat_sessions_user_pinned_updated_idx ON chat_sessions(user_id, pinned DESC, updated_at DESC);
CREATE INDEX IF NOT EXISTS chat_sessions_user_created_idx ON chat_sessions(user_id, created_at DESC);
`)
	return err
}
