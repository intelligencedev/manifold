package databases

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"manifold/internal/persistence"
	"manifold/internal/secrets"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var namedSecretNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.@-]{0,127}$`)

func namedSecretAAD(userID int64, name string) string {
	return fmt.Sprintf("named_secrets/%d/%s", userID, name)
}

func normalizeNamedSecretName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("name required")
	}
	if !namedSecretNamePattern.MatchString(name) {
		return "", errors.New("name must start with a letter and contain only letters, numbers, and _ . @ -")
	}
	return name, nil
}

// NewNamedSecretsStore returns a Postgres-backed store when pool is set, otherwise memory.
func NewNamedSecretsStore(pool *pgxpool.Pool) persistence.NamedSecretsStore {
	return NewNamedSecretsStoreWithCodec(pool, nil)
}

// NewNamedSecretsStoreWithCodec returns a Postgres or memory store with an optional codec.
func NewNamedSecretsStoreWithCodec(pool *pgxpool.Pool, codec secrets.Codec) persistence.NamedSecretsStore {
	if pool == nil {
		return &memNamedSecretsStore{m: map[int64]map[string]memNamedSecret{}}
	}
	return &pgNamedSecretsStore{pool: pool, codec: codec}
}

// NewSQLiteNamedSecretsStore constructs a SQLite-backed named secrets store.
func NewSQLiteNamedSecretsStore(db *sql.DB) persistence.NamedSecretsStore {
	return NewSQLiteNamedSecretsStoreWithCodec(db, nil)
}

// NewSQLiteNamedSecretsStoreWithCodec constructs a SQLite store with an optional codec.
func NewSQLiteNamedSecretsStoreWithCodec(db *sql.DB, codec secrets.Codec) persistence.NamedSecretsStore {
	return &sqliteNamedSecretsStore{db: db, codec: codec}
}

type memNamedSecret struct {
	meta  persistence.NamedSecret
	value string
}

type memNamedSecretsStore struct {
	mu sync.RWMutex
	m  map[int64]map[string]memNamedSecret
}

func (s *memNamedSecretsStore) Init(ctx context.Context) error { return nil }

func (s *memNamedSecretsStore) List(ctx context.Context, userID int64) ([]persistence.NamedSecret, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	byName := s.m[userID]
	out := make([]persistence.NamedSecret, 0, len(byName))
	for _, item := range byName {
		meta := item.meta
		meta.HasValue = strings.TrimSpace(item.value) != ""
		out = append(out, meta)
	}
	return out, nil
}

func (s *memNamedSecretsStore) Get(ctx context.Context, userID int64, name string) (persistence.NamedSecret, bool, error) {
	name = strings.TrimSpace(name)
	s.mu.RLock()
	defer s.mu.RUnlock()
	item, ok := s.m[userID][name]
	if !ok {
		return persistence.NamedSecret{}, false, nil
	}
	meta := item.meta
	meta.HasValue = strings.TrimSpace(item.value) != ""
	return meta, true, nil
}

func (s *memNamedSecretsStore) GetValue(ctx context.Context, userID int64, name string) (string, bool, error) {
	name = strings.TrimSpace(name)
	s.mu.RLock()
	defer s.mu.RUnlock()
	item, ok := s.m[userID][name]
	if !ok {
		return "", false, nil
	}
	return item.value, true, nil
}

func (s *memNamedSecretsStore) Upsert(ctx context.Context, userID int64, secret persistence.NamedSecret, value string) (persistence.NamedSecret, error) {
	name, err := normalizeNamedSecretName(secret.Name)
	if err != nil {
		return persistence.NamedSecret{}, err
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[userID] == nil {
		s.m[userID] = map[string]memNamedSecret{}
	}
	existing, ok := s.m[userID][name]
	meta := persistence.NamedSecret{
		ID:          existing.meta.ID,
		UserID:      userID,
		Name:        name,
		Description: strings.TrimSpace(secret.Description),
		CreatedAt:   existing.meta.CreatedAt,
		UpdatedAt:   now,
	}
	if !ok {
		meta.ID = int64(len(s.m[userID]) + 1)
		meta.CreatedAt = now
	}
	storedValue := existing.value
	if strings.TrimSpace(value) != "" {
		storedValue = value
	} else if !ok {
		return persistence.NamedSecret{}, errors.New("value required")
	}
	meta.HasValue = strings.TrimSpace(storedValue) != ""
	s.m[userID][name] = memNamedSecret{meta: meta, value: storedValue}
	return meta, nil
}

func (s *memNamedSecretsStore) Delete(ctx context.Context, userID int64, name string) error {
	name = strings.TrimSpace(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[userID] == nil {
		return nil
	}
	delete(s.m[userID], name)
	return nil
}

type sqliteNamedSecretsStore struct {
	db       *sql.DB
	codec    secrets.Codec
	initOnce sync.Once
	initErr  error
}

func (s *sqliteNamedSecretsStore) ensureCodec() (secrets.Codec, error) {
	codec, err := databaseSecretCodec(s.codec)
	if err != nil {
		return nil, err
	}
	s.codec = codec
	return codec, nil
}

func (s *sqliteNamedSecretsStore) Init(ctx context.Context) error {
	if s.db == nil {
		return errors.New("sqlite named secrets store requires db")
	}
	if _, err := s.ensureCodec(); err != nil {
		return err
	}
	s.initOnce.Do(func() {
		_, s.initErr = s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS named_secrets (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL DEFAULT 0,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	value TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	UNIQUE(user_id, name)
);
CREATE INDEX IF NOT EXISTS named_secrets_user_name_idx ON named_secrets(user_id, name);
`)
	})
	return s.initErr
}

func (s *sqliteNamedSecretsStore) List(ctx context.Context, userID int64) ([]persistence.NamedSecret, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, user_id, name, description, value, created_at, updated_at
FROM named_secrets WHERE user_id = ? ORDER BY LOWER(name)`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []persistence.NamedSecret{}
	for rows.Next() {
		item, err := scanSQLiteNamedSecret(rows)
		if err != nil {
			return nil, err
		}
		item.Value = ""
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *sqliteNamedSecretsStore) Get(ctx context.Context, userID int64, name string) (persistence.NamedSecret, bool, error) {
	if err := s.Init(ctx); err != nil {
		return persistence.NamedSecret{}, false, err
	}
	row := s.db.QueryRowContext(ctx, `
SELECT id, user_id, name, description, value, created_at, updated_at
FROM named_secrets WHERE user_id = ? AND name = ?`, userID, strings.TrimSpace(name))
	item, err := scanSQLiteNamedSecret(row)
	if errors.Is(err, sql.ErrNoRows) {
		return persistence.NamedSecret{}, false, nil
	}
	if err != nil {
		return persistence.NamedSecret{}, false, err
	}
	item.Value = ""
	return item, true, nil
}

func (s *sqliteNamedSecretsStore) GetValue(ctx context.Context, userID int64, name string) (string, bool, error) {
	if err := s.Init(ctx); err != nil {
		return "", false, err
	}
	codec, err := s.ensureCodec()
	if err != nil {
		return "", false, err
	}
	name = strings.TrimSpace(name)
	var sealed string
	err = s.db.QueryRowContext(ctx, `SELECT value FROM named_secrets WHERE user_id = ? AND name = ?`, userID, name).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	opened, err := openSecretString(codec, sealed, namedSecretAAD(userID, name), "named secret value")
	if err != nil {
		return "", false, err
	}
	return opened, true, nil
}

func (s *sqliteNamedSecretsStore) Upsert(ctx context.Context, userID int64, secret persistence.NamedSecret, value string) (persistence.NamedSecret, error) {
	if err := s.Init(ctx); err != nil {
		return persistence.NamedSecret{}, err
	}
	codec, err := s.ensureCodec()
	if err != nil {
		return persistence.NamedSecret{}, err
	}
	name, err := normalizeNamedSecretName(secret.Name)
	if err != nil {
		return persistence.NamedSecret{}, err
	}
	existing, found, err := s.Get(ctx, userID, name)
	if err != nil {
		return persistence.NamedSecret{}, err
	}
	value = strings.TrimSpace(value)
	var sealed string
	if value != "" {
		sealed, err = sealSecretString(codec, value, namedSecretAAD(userID, name), "named secret value")
		if err != nil {
			return persistence.NamedSecret{}, err
		}
	} else if !found {
		return persistence.NamedSecret{}, errors.New("value required")
	} else {
		err = s.db.QueryRowContext(ctx, `SELECT value FROM named_secrets WHERE user_id = ? AND name = ?`, userID, name).Scan(&sealed)
		if err != nil {
			return persistence.NamedSecret{}, err
		}
	}
	now := time.Now().UTC()
	createdAt := now
	if found {
		createdAt = existing.CreatedAt
	}
	row := s.db.QueryRowContext(ctx, `
INSERT INTO named_secrets(user_id, name, description, value, created_at, updated_at)
VALUES(?, ?, ?, ?, ?, ?)
ON CONFLICT(user_id, name) DO UPDATE SET
	description = excluded.description,
	value = excluded.value,
	updated_at = excluded.updated_at
RETURNING id, user_id, name, description, value, created_at, updated_at`,
		userID, name, strings.TrimSpace(secret.Description), sealed, createdAt, now)
	item, err := scanSQLiteNamedSecret(row)
	if err != nil {
		return persistence.NamedSecret{}, err
	}
	item.Value = ""
	return item, nil
}

func (s *sqliteNamedSecretsStore) Delete(ctx context.Context, userID int64, name string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM named_secrets WHERE user_id = ? AND name = ?`, userID, strings.TrimSpace(name))
	return err
}

func scanSQLiteNamedSecret(row interface{ Scan(dest ...any) error }) (persistence.NamedSecret, error) {
	var item persistence.NamedSecret
	var sealed string
	if err := row.Scan(&item.ID, &item.UserID, &item.Name, &item.Description, &sealed, &item.CreatedAt, &item.UpdatedAt); err != nil {
		return persistence.NamedSecret{}, err
	}
	item.HasValue = strings.TrimSpace(sealed) != ""
	return item, nil
}

type pgNamedSecretsStore struct {
	pool  *pgxpool.Pool
	codec secrets.Codec
}

func (s *pgNamedSecretsStore) Init(ctx context.Context) error {
	codec, err := databaseSecretCodec(s.codec)
	if err != nil {
		return err
	}
	s.codec = codec
	_, err = s.pool.Exec(ctx, `
CREATE TABLE IF NOT EXISTS named_secrets (
	id BIGSERIAL PRIMARY KEY,
	user_id BIGINT NOT NULL DEFAULT 0,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	value TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS named_secrets_user_name_uidx ON named_secrets(user_id, name);
CREATE INDEX IF NOT EXISTS named_secrets_user_name_idx ON named_secrets(user_id, name);
`)
	return err
}

func (s *pgNamedSecretsStore) List(ctx context.Context, userID int64) ([]persistence.NamedSecret, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, user_id, name, description, value, created_at, updated_at
FROM named_secrets WHERE user_id = $1 ORDER BY LOWER(name)`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []persistence.NamedSecret{}
	for rows.Next() {
		item, err := scanPostgresNamedSecret(rows)
		if err != nil {
			return nil, err
		}
		item.Value = ""
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *pgNamedSecretsStore) Get(ctx context.Context, userID int64, name string) (persistence.NamedSecret, bool, error) {
	row := s.pool.QueryRow(ctx, `
SELECT id, user_id, name, description, value, created_at, updated_at
FROM named_secrets WHERE user_id = $1 AND name = $2`, userID, strings.TrimSpace(name))
	item, err := scanPostgresNamedSecret(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return persistence.NamedSecret{}, false, nil
	}
	if err != nil {
		return persistence.NamedSecret{}, false, err
	}
	item.Value = ""
	return item, true, nil
}

func (s *pgNamedSecretsStore) GetValue(ctx context.Context, userID int64, name string) (string, bool, error) {
	codec, err := databaseSecretCodec(s.codec)
	if err != nil {
		return "", false, err
	}
	s.codec = codec
	name = strings.TrimSpace(name)
	var sealed string
	err = s.pool.QueryRow(ctx, `SELECT value FROM named_secrets WHERE user_id = $1 AND name = $2`, userID, name).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	opened, err := openSecretString(codec, sealed, namedSecretAAD(userID, name), "named secret value")
	if err != nil {
		return "", false, err
	}
	return opened, true, nil
}

func (s *pgNamedSecretsStore) Upsert(ctx context.Context, userID int64, secret persistence.NamedSecret, value string) (persistence.NamedSecret, error) {
	codec, err := databaseSecretCodec(s.codec)
	if err != nil {
		return persistence.NamedSecret{}, err
	}
	s.codec = codec
	name, err := normalizeNamedSecretName(secret.Name)
	if err != nil {
		return persistence.NamedSecret{}, err
	}
	existing, found, err := s.Get(ctx, userID, name)
	if err != nil {
		return persistence.NamedSecret{}, err
	}
	value = strings.TrimSpace(value)
	var sealed string
	if value != "" {
		sealed, err = sealSecretString(codec, value, namedSecretAAD(userID, name), "named secret value")
		if err != nil {
			return persistence.NamedSecret{}, err
		}
	} else if !found {
		return persistence.NamedSecret{}, errors.New("value required")
	} else {
		err = s.pool.QueryRow(ctx, `SELECT value FROM named_secrets WHERE user_id = $1 AND name = $2`, userID, name).Scan(&sealed)
		if err != nil {
			return persistence.NamedSecret{}, err
		}
	}
	now := time.Now().UTC()
	createdAt := now
	if found {
		createdAt = existing.CreatedAt
	}
	row := s.pool.QueryRow(ctx, `
INSERT INTO named_secrets(user_id, name, description, value, created_at, updated_at)
VALUES($1, $2, $3, $4, $5, $6)
ON CONFLICT (user_id, name) DO UPDATE SET
	description = EXCLUDED.description,
	value = EXCLUDED.value,
	updated_at = EXCLUDED.updated_at
RETURNING id, user_id, name, description, value, created_at, updated_at`,
		userID, name, strings.TrimSpace(secret.Description), sealed, createdAt, now)
	item, err := scanPostgresNamedSecret(row)
	if err != nil {
		return persistence.NamedSecret{}, err
	}
	item.Value = ""
	return item, nil
}

func (s *pgNamedSecretsStore) Delete(ctx context.Context, userID int64, name string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM named_secrets WHERE user_id = $1 AND name = $2`, userID, strings.TrimSpace(name))
	return err
}

func scanPostgresNamedSecret(row interface{ Scan(dest ...any) error }) (persistence.NamedSecret, error) {
	var item persistence.NamedSecret
	var sealed string
	if err := row.Scan(&item.ID, &item.UserID, &item.Name, &item.Description, &sealed, &item.CreatedAt, &item.UpdatedAt); err != nil {
		return persistence.NamedSecret{}, err
	}
	item.HasValue = strings.TrimSpace(sealed) != ""
	return item, nil
}
