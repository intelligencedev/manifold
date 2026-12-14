package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	persist "manifold/internal/persistence"
	"manifold/internal/secrets"
)

type sqliteMCPStore struct {
	db *sql.DB
	sqliteSecretCodec
}

func NewSQLiteMCPStore(db *sql.DB) persist.MCPStore {
	return &sqliteMCPStore{db: db}
}

func NewSQLiteMCPStoreWithCodec(db *sql.DB, codec secrets.Codec) persist.MCPStore {
	return &sqliteMCPStore{db: db, sqliteSecretCodec: sqliteSecretCodec{codec: codec}}
}

func (s *sqliteMCPStore) Init(ctx context.Context) error {
	if s.db == nil {
		return errors.New("sqlite mcp store requires db")
	}
	codec, err := s.ensureCodec()
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
	CREATE TABLE IF NOT EXISTS mcp_servers (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL DEFAULT 0,
	name TEXT NOT NULL,
	command TEXT NOT NULL DEFAULT '',
	args TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(args)),
	env TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(env)),
	url TEXT NOT NULL DEFAULT '',
	headers TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(headers)),
	bearer_token TEXT NOT NULL DEFAULT '',
	origin TEXT NOT NULL DEFAULT '',
	protocol_version TEXT NOT NULL DEFAULT '',
	keep_alive_seconds INTEGER NOT NULL DEFAULT 0,
	disabled INTEGER NOT NULL DEFAULT 0,
	oauth_provider TEXT NOT NULL DEFAULT '',
	oauth_client_id TEXT NOT NULL DEFAULT '',
	oauth_client_secret TEXT NOT NULL DEFAULT '',
	oauth_access_token TEXT NOT NULL DEFAULT '',
	oauth_refresh_token TEXT NOT NULL DEFAULT '',
	oauth_expires_at DATETIME,
	oauth_scopes TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(oauth_scopes)),
	UNIQUE(user_id, name)
	);
	`)
	if err != nil {
		return err
	}
	return backfillSQLiteMCPSecrets(ctx, s.db, codec)
}

func (s *sqliteMCPStore) List(ctx context.Context, userID int64) ([]persist.MCPServer, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, user_id, name, command, args, env, url, headers, bearer_token, origin, protocol_version, keep_alive_seconds, disabled,
	oauth_provider, oauth_client_id, oauth_client_secret, oauth_access_token, oauth_refresh_token, oauth_expires_at, oauth_scopes
FROM mcp_servers
WHERE user_id = ?
ORDER BY name ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []persist.MCPServer{}
	for rows.Next() {
		srv, err := scanSQLiteMCPServer(rows)
		if err != nil {
			return nil, err
		}
		srv, err = decryptMCPServerFromStore(s.codec, srv)
		if err != nil {
			return nil, err
		}
		out = append(out, srv)
	}
	return out, rows.Err()
}

func (s *sqliteMCPStore) GetByName(ctx context.Context, userID int64, name string) (persist.MCPServer, bool, error) {
	if err := s.Init(ctx); err != nil {
		return persist.MCPServer{}, false, err
	}
	row := s.db.QueryRowContext(ctx, `
SELECT id, user_id, name, command, args, env, url, headers, bearer_token, origin, protocol_version, keep_alive_seconds, disabled,
	oauth_provider, oauth_client_id, oauth_client_secret, oauth_access_token, oauth_refresh_token, oauth_expires_at, oauth_scopes
FROM mcp_servers
WHERE user_id = ? AND name = ?`, userID, name)
	srv, err := scanSQLiteMCPServer(row)
	if errors.Is(err, sql.ErrNoRows) {
		return persist.MCPServer{}, false, nil
	}
	if err != nil {
		return persist.MCPServer{}, false, err
	}
	srv, err = decryptMCPServerFromStore(s.codec, srv)
	if err != nil {
		return persist.MCPServer{}, false, err
	}
	return srv, true, nil
}

func (s *sqliteMCPStore) Upsert(ctx context.Context, userID int64, srv persist.MCPServer) (persist.MCPServer, error) {
	if strings.TrimSpace(srv.Name) == "" {
		return persist.MCPServer{}, errors.New("name required")
	}
	if err := s.Init(ctx); err != nil {
		return persist.MCPServer{}, err
	}
	toStore, err := encryptMCPServerForStore(s.codec, userID, srv)
	if err != nil {
		return persist.MCPServer{}, err
	}
	var expiresAt any
	if !srv.OAuthExpiresAt.IsZero() {
		expiresAt = srv.OAuthExpiresAt.UTC()
	}
	row := s.db.QueryRowContext(ctx, `
INSERT INTO mcp_servers(user_id, name, command, args, env, url, headers, bearer_token, origin, protocol_version, keep_alive_seconds, disabled,
	oauth_provider, oauth_client_id, oauth_client_secret, oauth_access_token, oauth_refresh_token, oauth_expires_at, oauth_scopes)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(user_id, name) DO UPDATE SET
	command = excluded.command,
	args = excluded.args,
	env = excluded.env,
	url = excluded.url,
	headers = excluded.headers,
	bearer_token = excluded.bearer_token,
	origin = excluded.origin,
	protocol_version = excluded.protocol_version,
	keep_alive_seconds = excluded.keep_alive_seconds,
	disabled = excluded.disabled,
	oauth_provider = excluded.oauth_provider,
	oauth_client_id = excluded.oauth_client_id,
	oauth_client_secret = excluded.oauth_client_secret,
	oauth_access_token = excluded.oauth_access_token,
	oauth_refresh_token = excluded.oauth_refresh_token,
	oauth_expires_at = excluded.oauth_expires_at,
		oauth_scopes = excluded.oauth_scopes
	RETURNING id
	`, userID, srv.Name, srv.Command, encodeJSON(srv.Args, "[]"), encodeJSON(toStore.Env, "{}"), srv.URL, encodeJSON(toStore.Headers, "{}"),
		toStore.BearerToken, srv.Origin, srv.ProtocolVersion, srv.KeepAliveSeconds, srv.Disabled, srv.OAuthProvider, srv.OAuthClientID, toStore.OAuthClientSecret,
		toStore.OAuthAccessToken, toStore.OAuthRefreshToken, expiresAt, encodeJSON(srv.OAuthScopes, "[]"))
	if err := row.Scan(&srv.ID); err != nil {
		return persist.MCPServer{}, err
	}
	srv.UserID = userID
	return srv, nil
}

func (s *sqliteMCPStore) Delete(ctx context.Context, userID int64, name string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM mcp_servers WHERE user_id = ? AND name = ?`, userID, name)
	return err
}

func scanSQLiteMCPServer(row interface{ Scan(dest ...any) error }) (persist.MCPServer, error) {
	var srv persist.MCPServer
	var args, env, headers, scopes string
	var expiresAt sql.NullTime
	if err := row.Scan(
		&srv.ID, &srv.UserID, &srv.Name, &srv.Command, &args, &env, &srv.URL, &headers, &srv.BearerToken, &srv.Origin, &srv.ProtocolVersion,
		&srv.KeepAliveSeconds, &srv.Disabled, &srv.OAuthProvider, &srv.OAuthClientID, &srv.OAuthClientSecret, &srv.OAuthAccessToken, &srv.OAuthRefreshToken, &expiresAt, &scopes,
	); err != nil {
		return persist.MCPServer{}, err
	}
	_ = json.Unmarshal([]byte(args), &srv.Args)
	_ = json.Unmarshal([]byte(env), &srv.Env)
	_ = json.Unmarshal([]byte(headers), &srv.Headers)
	_ = json.Unmarshal([]byte(scopes), &srv.OAuthScopes)
	if expiresAt.Valid {
		srv.OAuthExpiresAt = expiresAt.Time.UTC()
	}
	return srv, nil
}
