package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"manifold/internal/persistence"
	"manifold/internal/secrets"
)

type memMCPStore struct {
	mu     sync.RWMutex
	m      map[int64]map[string]persistence.MCPServer
	nextID int64
}

func (s *memMCPStore) Init(ctx context.Context) error { return nil }

func (s *memMCPStore) List(ctx context.Context, userID int64) ([]persistence.MCPServer, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	userMap := s.m[userID]
	if userMap == nil {
		return []persistence.MCPServer{}, nil
	}
	out := make([]persistence.MCPServer, 0, len(userMap))
	for _, v := range userMap {
		out = append(out, v)
	}
	// Sort by name
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && strings.ToLower(out[j].Name) < strings.ToLower(out[j-1].Name); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

func (s *memMCPStore) GetByName(ctx context.Context, userID int64, name string) (persistence.MCPServer, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if userMap := s.m[userID]; userMap != nil {
		v, ok := userMap[name]
		return v, ok, nil
	}
	return persistence.MCPServer{}, false, nil
}

func (s *memMCPStore) Upsert(ctx context.Context, userID int64, srv persistence.MCPServer) (persistence.MCPServer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(srv.Name) == "" {
		return persistence.MCPServer{}, errors.New("name required")
	}
	if s.m[userID] == nil {
		s.m[userID] = map[string]persistence.MCPServer{}
	}
	srv.UserID = userID
	// Assign a new ID if this is a new entry (ID not set or doesn't exist)
	if existing, ok := s.m[userID][srv.Name]; ok {
		srv.ID = existing.ID
	} else {
		s.nextID++
		srv.ID = s.nextID
	}
	s.m[userID][srv.Name] = srv
	return srv, nil
}

func (s *memMCPStore) Delete(ctx context.Context, userID int64, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[userID] == nil {
		return nil
	}
	delete(s.m[userID], name)
	return nil
}

type mcpSecretRecord struct {
	ID                int64
	UserID            int64
	Name              string
	Env               map[string]string
	Headers           map[string]string
	BearerToken       string
	OAuthClientSecret string
	OAuthAccessToken  string
	OAuthRefreshToken string
}

func backfillSQLiteMCPSecrets(ctx context.Context, db *sql.DB, codec secrets.Codec) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `SELECT id, user_id, name, env, headers, bearer_token, oauth_client_secret, oauth_access_token, oauth_refresh_token FROM mcp_servers`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	records, err := scanMCPSecretRecords(rows)
	if err != nil {
		return err
	}

	for _, record := range records {
		if !mcpRecordNeedsBackfill(codec, record) {
			continue
		}
		encrypted, err := encryptMCPServerForStore(codec, record.UserID, persistence.MCPServer{
			UserID:            record.UserID,
			Name:              record.Name,
			Env:               record.Env,
			Headers:           record.Headers,
			BearerToken:       record.BearerToken,
			OAuthClientSecret: record.OAuthClientSecret,
			OAuthAccessToken:  record.OAuthAccessToken,
			OAuthRefreshToken: record.OAuthRefreshToken,
		})
		if err != nil {
			return fmt.Errorf("backfill mcp secrets id=%d: %w", record.ID, err)
		}
		env, _ := json.Marshal(encrypted.Env)
		headers, _ := json.Marshal(encrypted.Headers)
		if _, err := tx.ExecContext(ctx, `UPDATE mcp_servers SET env = ?, headers = ?, bearer_token = ?, oauth_client_secret = ?, oauth_access_token = ?, oauth_refresh_token = ? WHERE id = ?`,
			string(env), string(headers), encrypted.BearerToken, encrypted.OAuthClientSecret, encrypted.OAuthAccessToken, encrypted.OAuthRefreshToken, record.ID); err != nil {
			return fmt.Errorf("update mcp secret backfill id=%d: %w", record.ID, err)
		}
	}
	return tx.Commit()
}

func scanMCPSecretRecords(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]mcpSecretRecord, error) {
	var records []mcpSecretRecord
	for rows.Next() {
		var record mcpSecretRecord
		var env, headers []byte
		if err := rows.Scan(&record.ID, &record.UserID, &record.Name, &env, &headers, &record.BearerToken, &record.OAuthClientSecret, &record.OAuthAccessToken, &record.OAuthRefreshToken); err != nil {
			return nil, err
		}
		if len(env) > 0 {
			if err := json.Unmarshal(env, &record.Env); err != nil {
				return nil, fmt.Errorf("mcp env id=%d: %w", record.ID, err)
			}
		}
		if len(headers) > 0 {
			if err := json.Unmarshal(headers, &record.Headers); err != nil {
				return nil, fmt.Errorf("mcp headers id=%d: %w", record.ID, err)
			}
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

func mcpRecordNeedsBackfill(codec secrets.Codec, record mcpSecretRecord) bool {
	for _, value := range []string{record.BearerToken, record.OAuthClientSecret, record.OAuthAccessToken, record.OAuthRefreshToken} {
		if value != "" && !codec.IsSealed(value) {
			return true
		}
	}
	for _, value := range record.Headers {
		if value != "" && !codec.IsSealed(value) {
			return true
		}
	}
	for key, value := range record.Env {
		if isSecretMapKey(key) && value != "" && !codec.IsSealed(value) {
			return true
		}
	}
	return false
}
