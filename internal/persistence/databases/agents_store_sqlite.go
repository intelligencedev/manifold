package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"manifold/internal/persistence"
	"manifold/internal/secrets"
)

type sqliteSpecStore struct {
	db *sql.DB
	sqliteSecretCodec
	schema schemaOnce
}

func NewSQLiteAgentsStore(db *sql.DB) persistence.AgentsStore {
	return &sqliteSpecStore{db: db}
}

func NewSQLiteAgentsStoreWithCodec(db *sql.DB, codec secrets.Codec) persistence.AgentsStore {
	return &sqliteSpecStore{db: db, sqliteSecretCodec: sqliteSecretCodec{codec: codec}}
}

func (s *sqliteSpecStore) Init(ctx context.Context) error {
	if s.db == nil {
		return errors.New("sqlite agents store requires db")
	}
	codec, err := s.ensureCodec()
	if err != nil {
		return err
	}
	return s.schema.Do(func() error {
		if err := migrateLegacySQLiteTable(ctx, s.db, "specialists", "agents"); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `
	CREATE TABLE IF NOT EXISTS agents (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	base_url TEXT NOT NULL DEFAULT '',
	api_key TEXT NOT NULL DEFAULT '',
	api_key_secret TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	summary_context_window_tokens INTEGER NOT NULL DEFAULT 0,
	enable_tools INTEGER NOT NULL DEFAULT 0,
	request_info_enabled INTEGER DEFAULT NULL,
	desktop_control INTEGER NOT NULL DEFAULT 0,
	image_generation INTEGER NOT NULL DEFAULT 0,
	video_generation INTEGER NOT NULL DEFAULT 0,
	auto_discover INTEGER DEFAULT NULL,
	paused INTEGER NOT NULL DEFAULT 0,
	allow_tools TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(allow_tools)),
	reasoning_effort TEXT NOT NULL DEFAULT '',
	system TEXT NOT NULL DEFAULT '',
	extra_headers TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(extra_headers)),
	extra_params TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(extra_params)),
	harness TEXT DEFAULT NULL,
	provider TEXT NOT NULL DEFAULT '',
	UNIQUE(user_id, name)
	);
	CREATE INDEX IF NOT EXISTS agents_user_name_idx ON agents(user_id, name);
	`); err != nil {
			return err
		}
		if err := ensureSQLiteColumn(ctx, s.db, "agents", "video_generation", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureSQLiteColumn(ctx, s.db, "agents", "api_key_secret", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if err := ensureSQLiteColumn(ctx, s.db, "agents", "desktop_control", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		return backfillSQLiteAgentSecrets(ctx, s.db, codec)
	})
}

func (s *sqliteSpecStore) List(ctx context.Context, userID int64) ([]persistence.Agent, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,user_id,name,description,base_url,api_key,api_key_secret,model,summary_context_window_tokens,enable_tools,request_info_enabled,desktop_control,image_generation,video_generation,auto_discover,paused,allow_tools,reasoning_effort,system,extra_headers,extra_params,harness,provider FROM agents WHERE user_id=? ORDER BY LOWER(name)`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []persistence.Agent{}
	for rows.Next() {
		sp, err := scanSQLiteAgent(rows)
		if err != nil {
			return nil, err
		}
		sp, err = decryptAgentFromStore(s.codec, sp)
		if err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// ListForDisplay returns non-secret agent configuration even when a
// legacy encrypted credential cannot be opened with the active key.
func (s *sqliteSpecStore) ListForDisplay(ctx context.Context, userID int64) ([]persistence.Agent, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,user_id,name,description,base_url,api_key,api_key_secret,model,summary_context_window_tokens,enable_tools,request_info_enabled,desktop_control,image_generation,video_generation,auto_discover,paused,allow_tools,reasoning_effort,system,extra_headers,extra_params,harness,provider FROM agents WHERE user_id=? ORDER BY LOWER(name)`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []persistence.Agent{}
	for rows.Next() {
		sp, err := scanSQLiteAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, agentForDisplay(s.codec, sp))
	}
	return out, rows.Err()
}

func (s *sqliteSpecStore) GetByName(ctx context.Context, userID int64, name string) (persistence.Agent, bool, error) {
	if err := s.Init(ctx); err != nil {
		return persistence.Agent{}, false, err
	}
	row := s.db.QueryRowContext(ctx, `SELECT id,user_id,name,description,base_url,api_key,api_key_secret,model,summary_context_window_tokens,enable_tools,request_info_enabled,desktop_control,image_generation,video_generation,auto_discover,paused,allow_tools,reasoning_effort,system,extra_headers,extra_params,harness,provider FROM agents WHERE user_id=? AND name=?`, userID, name)
	sp, err := scanSQLiteAgent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return persistence.Agent{}, false, nil
	}
	if err != nil {
		return persistence.Agent{}, false, err
	}
	sp, err = decryptAgentFromStore(s.codec, sp)
	if err != nil {
		return persistence.Agent{}, false, err
	}
	return sp, true, nil
}

func (s *sqliteSpecStore) GetForDisplay(ctx context.Context, userID int64, name string) (persistence.Agent, bool, error) {
	if err := s.Init(ctx); err != nil {
		return persistence.Agent{}, false, err
	}
	row := s.db.QueryRowContext(ctx, `SELECT id,user_id,name,description,base_url,api_key,api_key_secret,model,summary_context_window_tokens,enable_tools,request_info_enabled,desktop_control,image_generation,video_generation,auto_discover,paused,allow_tools,reasoning_effort,system,extra_headers,extra_params,harness,provider FROM agents WHERE user_id=? AND name=?`, userID, name)
	sp, err := scanSQLiteAgent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return persistence.Agent{}, false, nil
	}
	if err != nil {
		return persistence.Agent{}, false, err
	}
	return agentForDisplay(s.codec, sp), true, nil
}

func (s *sqliteSpecStore) Upsert(ctx context.Context, userID int64, sp persistence.Agent) (persistence.Agent, error) {
	if strings.TrimSpace(sp.Name) == "" {
		return persistence.Agent{}, errors.New("name required")
	}
	if err := s.Init(ctx); err != nil {
		return persistence.Agent{}, err
	}
	preserveUnavailableCredentials := false
	if existing, _, err := s.GetByName(ctx, userID, sp.Name); err != nil {
		// Never carry an unreadable envelope across targets. Preserve it only
		// for a verified metadata-only edit, or allow an explicit replacement.
		display, ok, readErr := s.GetForDisplay(ctx, userID, sp.Name)
		if readErr != nil || !ok || !display.CredentialsUnavailable {
			return persistence.Agent{}, err
		}
		if shouldPreserveExistingAPIKey(sp.APIKey) {
			if !sameCredentialTarget(display, sp) {
				return persistence.Agent{}, errors.New("replace unavailable credentials before changing the agent endpoint")
			}
			preserveUnavailableCredentials = true
			sp.APIKey = ""
		} else {
			sp = discardUnavailableAgentSecrets(sp)
		}
	} else {
		sp = preserveExistingAgentSecrets(existing, sp)
	}
	toStore, err := encryptAgentForStore(s.codec, userID, sp)
	if err != nil {
		return persistence.Agent{}, err
	}
	allow, _ := json.Marshal(sp.AllowTools)
	headers, _ := json.Marshal(toStore.ExtraHeaders)
	params, _ := json.Marshal(sp.ExtraParams)
	harness := encodeAgentHarness(sp.Harness)
	row := s.db.QueryRowContext(ctx, `
INSERT INTO agents(user_id,name,description,base_url,api_key,api_key_secret,model,summary_context_window_tokens,enable_tools,request_info_enabled,desktop_control,image_generation,video_generation,auto_discover,paused,allow_tools,reasoning_effort,system,extra_headers,extra_params,harness,provider)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(user_id, name) DO UPDATE SET
	description=excluded.description,
	base_url=excluded.base_url,
	api_key=CASE
		WHEN ?23 THEN agents.api_key
		ELSE excluded.api_key
	END,
	api_key_secret=excluded.api_key_secret,
	model=excluded.model,
	summary_context_window_tokens=excluded.summary_context_window_tokens,
	enable_tools=excluded.enable_tools,
	request_info_enabled=excluded.request_info_enabled,
	desktop_control=excluded.desktop_control,
	image_generation=excluded.image_generation,
	video_generation=excluded.video_generation,
	auto_discover=excluded.auto_discover,
	paused=excluded.paused,
	allow_tools=excluded.allow_tools,
	reasoning_effort=excluded.reasoning_effort,
	system=excluded.system,
	extra_headers=CASE
		WHEN ?23 THEN agents.extra_headers
		ELSE excluded.extra_headers
	END,
		extra_params=excluded.extra_params,
		harness=excluded.harness,
		provider=excluded.provider
	RETURNING id, api_key, api_key_secret`, userID, sp.Name, sp.Description, sp.BaseURL, toStore.APIKey, strings.TrimSpace(sp.APIKeySecret), sp.Model, sp.SummaryContextWindowTokens, sp.EnableTools, nullableBool(sp.RequestInfoEnabled), sp.DesktopControl, sp.ImageGeneration, sp.VideoGeneration, nullableBool(sp.AutoDiscover), sp.Paused, string(allow), sp.ReasoningEffort, sp.System, string(headers), string(params), nullableJSON(harness), sp.Provider, preserveUnavailableCredentials)
	if err := row.Scan(&sp.ID, &sp.APIKey, &sp.APIKeySecret); err != nil {
		return persistence.Agent{}, err
	}
	sp.UserID = userID
	if preserveUnavailableCredentials {
		display, _, err := s.GetForDisplay(ctx, userID, sp.Name)
		return display, err
	}
	return decryptAgentFromStore(s.codec, sp)
}

func (s *sqliteSpecStore) Delete(ctx context.Context, userID int64, name string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM agents WHERE user_id=? AND name=?`, userID, name)
	return err
}

func scanSQLiteAgent(row interface{ Scan(dest ...any) error }) (persistence.Agent, error) {
	var sp persistence.Agent
	var allow, headers, params string
	var harness sql.NullString
	var requestInfo, autoDiscover sql.NullBool
	if err := row.Scan(&sp.ID, &sp.UserID, &sp.Name, &sp.Description, &sp.BaseURL, &sp.APIKey, &sp.APIKeySecret, &sp.Model, &sp.SummaryContextWindowTokens, &sp.EnableTools, &requestInfo, &sp.DesktopControl, &sp.ImageGeneration, &sp.VideoGeneration, &autoDiscover, &sp.Paused, &allow, &sp.ReasoningEffort, &sp.System, &headers, &params, &harness, &sp.Provider); err != nil {
		return persistence.Agent{}, err
	}
	_ = json.Unmarshal([]byte(allow), &sp.AllowTools)
	_ = json.Unmarshal([]byte(headers), &sp.ExtraHeaders)
	_ = json.Unmarshal([]byte(params), &sp.ExtraParams)
	if requestInfo.Valid {
		sp.RequestInfoEnabled = boolPtr(requestInfo.Bool)
	}
	if autoDiscover.Valid {
		sp.AutoDiscover = boolPtr(autoDiscover.Bool)
	}
	if harness.Valid {
		sp.Harness = decodeAgentHarness([]byte(harness.String))
	}
	return sp, nil
}

// SetPaused never round-trips a redacted editor projection through Upsert.
func (s *sqliteSpecStore) SetPaused(ctx context.Context, userID int64, name string, id int64, paused bool) (bool, error) {
	if err := s.Init(ctx); err != nil {
		return false, err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE agents SET paused=? WHERE user_id=? AND name=? AND id=?`, paused, userID, name, id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
