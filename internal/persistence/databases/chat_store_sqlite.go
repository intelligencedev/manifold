package databases

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"

	"manifold/internal/persistence"
)

func NewSQLiteChatStore(db *sql.DB) persistence.ChatStore {
	return &sqliteChatStore{db: db}
}

type sqliteChatStore struct {
	shadowFeedback atomic.Bool
	db             *sql.DB
}

func (s *sqliteChatStore) Init(ctx context.Context) error {
	if s.db == nil {
		return errors.New("sqlite chat store requires db")
	}
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS chat_sessions (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	kind TEXT NOT NULL DEFAULT 'chat',
	user_id INTEGER,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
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
	id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
	role TEXT NOT NULL,
	content TEXT NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	duration_ms INTEGER NULL
);
CREATE INDEX IF NOT EXISTS chat_messages_session_created_idx ON chat_messages(session_id, created_at);
CREATE INDEX IF NOT EXISTS chat_messages_session_julian_idx ON chat_messages(session_id, julianday(created_at));
CREATE INDEX IF NOT EXISTS chat_messages_previous_user_idx ON chat_messages(session_id, julianday(created_at)) WHERE lower(trim(role)) = 'user';
CREATE INDEX IF NOT EXISTS chat_sessions_user_updated_idx ON chat_sessions(user_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS chat_sessions_user_created_idx ON chat_sessions(user_id, created_at DESC);
`+projectMemorySchema+feedbackShadowSchema)
	if err != nil {
		return err
	}
	if err := ensureSQLiteColumn(ctx, s.db, "chat_messages", "duration_ms", "INTEGER NULL"); err != nil {
		return err
	}
	if err := ensureSQLiteColumn(ctx, s.db, "chat_sessions", "active_specialist", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensureSQLiteColumn(ctx, s.db, "chat_sessions", "active_team", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensureSQLiteColumn(ctx, s.db, "chat_sessions", "pinned", "BOOLEAN NOT NULL DEFAULT FALSE"); err != nil {
		return err
	}
	if err := ensureSQLiteColumn(ctx, s.db, "chat_messages", "project_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	return ensureSQLiteColumn(ctx, s.db, "chat_sessions", "zero_mem_enabled", "BOOLEAN NOT NULL DEFAULT FALSE")
}

func ensureSQLiteColumn(ctx context.Context, db *sql.DB, table, column, definition string) error {
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			cid          int
			name         string
			columnType   string
			notNull      int
			defaultValue any
			pk           int
		)
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, definition))
	return err
}
