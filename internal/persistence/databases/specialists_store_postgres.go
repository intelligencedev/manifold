package databases

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"manifold/internal/persistence"
	"manifold/internal/secrets"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func scanPostgresSpecialist(row interface{ Scan(dest ...any) error }) (persistence.Specialist, error) {
	var sp persistence.Specialist
	var allow, headers, params, harness []byte
	if err := row.Scan(&sp.ID, &sp.UserID, &sp.Name, &sp.Description, &sp.BaseURL, &sp.APIKey, &sp.APIKeySecret, &sp.Model, &sp.SummaryContextWindowTokens, &sp.EnableTools, &sp.RequestInfoEnabled, &sp.ImageGeneration, &sp.VideoGeneration, &sp.AutoDiscover, &sp.Paused, &allow, &sp.ReasoningEffort, &sp.System, &headers, &params, &harness, &sp.Provider); err != nil {
		return persistence.Specialist{}, err
	}
	_ = json.Unmarshal(allow, &sp.AllowTools)
	_ = json.Unmarshal(headers, &sp.ExtraHeaders)
	_ = json.Unmarshal(params, &sp.ExtraParams)
	sp.Harness = decodeSpecialistHarness(harness)
	return sp, nil
}

type pgSpecStore struct {
	pool  *pgxpool.Pool
	codec secrets.Codec
}

func (s *pgSpecStore) Init(ctx context.Context) error {
	codec, err := databaseSecretCodec(s.codec)
	if err != nil {
		return err
	}
	s.codec = codec
	_, err = s.pool.Exec(ctx, `
	CREATE TABLE IF NOT EXISTS specialists (
	id SERIAL PRIMARY KEY,
	user_id BIGINT NOT NULL DEFAULT 0,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	base_url TEXT NOT NULL DEFAULT '',
	api_key TEXT NOT NULL DEFAULT '',
	api_key_secret TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	summary_context_window_tokens INT NOT NULL DEFAULT 0,
	enable_tools BOOLEAN NOT NULL DEFAULT false,
	request_info_enabled BOOLEAN DEFAULT NULL,
	image_generation BOOLEAN NOT NULL DEFAULT false,
	video_generation BOOLEAN NOT NULL DEFAULT false,
	auto_discover BOOLEAN DEFAULT NULL,
	paused BOOLEAN NOT NULL DEFAULT false,
	allow_tools JSONB NOT NULL DEFAULT '[]',
	reasoning_effort TEXT NOT NULL DEFAULT '',
	system TEXT NOT NULL DEFAULT '',
	extra_headers JSONB NOT NULL DEFAULT '{}',
	extra_params JSONB NOT NULL DEFAULT '{}',
	harness JSONB DEFAULT NULL,
	provider TEXT NOT NULL DEFAULT ''
);

ALTER TABLE specialists
	ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT '';

ALTER TABLE specialists
	ADD COLUMN IF NOT EXISTS user_id BIGINT NOT NULL DEFAULT 0;

ALTER TABLE specialists
	ADD COLUMN IF NOT EXISTS provider TEXT NOT NULL DEFAULT '';

ALTER TABLE specialists
	ADD COLUMN IF NOT EXISTS summary_context_window_tokens INT NOT NULL DEFAULT 0;

ALTER TABLE specialists
	ADD COLUMN IF NOT EXISTS auto_discover BOOLEAN DEFAULT NULL;

ALTER TABLE specialists
	ADD COLUMN IF NOT EXISTS request_info_enabled BOOLEAN DEFAULT NULL;

ALTER TABLE specialists
	ADD COLUMN IF NOT EXISTS image_generation BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE specialists
	ADD COLUMN IF NOT EXISTS video_generation BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE specialists
	ADD COLUMN IF NOT EXISTS api_key_secret TEXT NOT NULL DEFAULT '';

ALTER TABLE specialists
	ADD COLUMN IF NOT EXISTS harness JSONB DEFAULT NULL;

ALTER TABLE specialists
	DROP CONSTRAINT IF EXISTS specialists_name_key;

	CREATE UNIQUE INDEX IF NOT EXISTS specialists_user_name_idx ON specialists(user_id, name);
	`)
	if err != nil {
		return err
	}
	return backfillPostgresSpecialistSecrets(ctx, s.pool, codec)
}

func (s *pgSpecStore) List(ctx context.Context, userID int64) ([]persistence.Specialist, error) {
	codec, err := databaseSecretCodec(s.codec)
	if err != nil {
		return nil, err
	}
	s.codec = codec
	rows, err := s.pool.Query(ctx, `SELECT id,user_id,name,description,base_url,api_key,api_key_secret,model,summary_context_window_tokens,enable_tools,request_info_enabled,image_generation,video_generation,auto_discover,paused,allow_tools,reasoning_effort,system,extra_headers,extra_params,harness,provider FROM specialists WHERE user_id=$1 ORDER BY LOWER(name)`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []persistence.Specialist
	for rows.Next() {
		sp, err := scanPostgresSpecialist(rows)
		if err != nil {
			return nil, err
		}
		sp, err = decryptSpecialistFromStore(codec, sp)
		if err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

func (s *pgSpecStore) ListForDisplay(ctx context.Context, userID int64) ([]persistence.Specialist, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id,user_id,name,description,base_url,api_key,api_key_secret,model,summary_context_window_tokens,enable_tools,request_info_enabled,image_generation,video_generation,auto_discover,paused,allow_tools,reasoning_effort,system,extra_headers,extra_params,harness,provider FROM specialists WHERE user_id=$1 ORDER BY LOWER(name)`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []persistence.Specialist{}
	for rows.Next() {
		sp, err := scanPostgresSpecialist(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, specialistForDisplay(s.codec, sp))
	}
	return out, rows.Err()
}

func (s *pgSpecStore) GetByName(ctx context.Context, userID int64, name string) (persistence.Specialist, bool, error) {
	codec, err := databaseSecretCodec(s.codec)
	if err != nil {
		return persistence.Specialist{}, false, err
	}
	s.codec = codec
	row := s.pool.QueryRow(ctx, `SELECT id,user_id,name,description,base_url,api_key,api_key_secret,model,summary_context_window_tokens,enable_tools,request_info_enabled,image_generation,video_generation,auto_discover,paused,allow_tools,reasoning_effort,system,extra_headers,extra_params,harness,provider FROM specialists WHERE user_id=$1 AND name=$2`, userID, name)
	sp, err := scanPostgresSpecialist(row)
	if err != nil {
		return persistence.Specialist{}, false, nil
	}
	sp, err = decryptSpecialistFromStore(codec, sp)
	if err != nil {
		return persistence.Specialist{}, false, err
	}
	return sp, true, nil
}

func (s *pgSpecStore) GetForDisplay(ctx context.Context, userID int64, name string) (persistence.Specialist, bool, error) {
	if err := s.Init(ctx); err != nil {
		return persistence.Specialist{}, false, err
	}
	row := s.pool.QueryRow(ctx, `SELECT id,user_id,name,description,base_url,api_key,api_key_secret,model,summary_context_window_tokens,enable_tools,request_info_enabled,image_generation,video_generation,auto_discover,paused,allow_tools,reasoning_effort,system,extra_headers,extra_params,harness,provider FROM specialists WHERE user_id=$1 AND name=$2`, userID, name)
	sp, err := scanPostgresSpecialist(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return persistence.Specialist{}, false, nil
	}
	if err != nil {
		return persistence.Specialist{}, false, err
	}
	return specialistForDisplay(s.codec, sp), true, nil
}

func (s *pgSpecStore) Upsert(ctx context.Context, userID int64, sp persistence.Specialist) (persistence.Specialist, error) {
	if strings.TrimSpace(sp.Name) == "" {
		return persistence.Specialist{}, errors.New("name required")
	}
	codec, err := databaseSecretCodec(s.codec)
	if err != nil {
		return persistence.Specialist{}, err
	}
	s.codec = codec
	preserveUnavailableCredentials := false
	if existing, _, err := s.GetByName(ctx, userID, sp.Name); err != nil {
		// Never carry an unreadable envelope across targets. Preserve it only
		// for a verified metadata-only edit, or allow an explicit replacement.
		display, ok, readErr := s.GetForDisplay(ctx, userID, sp.Name)
		if readErr != nil || !ok || !display.CredentialsUnavailable {
			return persistence.Specialist{}, err
		}
		if shouldPreserveExistingAPIKey(sp.APIKey) {
			if !sameCredentialTarget(display, sp) {
				return persistence.Specialist{}, errors.New("replace unavailable credentials before changing the specialist endpoint")
			}
			preserveUnavailableCredentials = true
			sp.APIKey = ""
		} else {
			sp = discardUnavailableSpecialistSecrets(sp)
		}
	} else {
		sp = preserveExistingSpecialistSecrets(existing, sp)
	}
	toStore, err := encryptSpecialistForStore(s.codec, userID, sp)
	if err != nil {
		return persistence.Specialist{}, err
	}
	allow, _ := json.Marshal(sp.AllowTools)
	headers, _ := json.Marshal(toStore.ExtraHeaders)
	params, _ := json.Marshal(sp.ExtraParams)
	harness := encodeSpecialistHarness(sp.Harness)
	row := s.pool.QueryRow(ctx, `
INSERT INTO specialists(user_id,name,description,base_url,api_key,api_key_secret,model,summary_context_window_tokens,enable_tools,request_info_enabled,image_generation,video_generation,auto_discover,paused,allow_tools,reasoning_effort,system,extra_headers,extra_params,harness,provider)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
		ON CONFLICT (user_id, name) DO UPDATE SET description=EXCLUDED.description, base_url=EXCLUDED.base_url,
		api_key=CASE
			WHEN $22 THEN specialists.api_key
			ELSE EXCLUDED.api_key
		END,
		api_key_secret=EXCLUDED.api_key_secret,
		model=EXCLUDED.model,
		summary_context_window_tokens=EXCLUDED.summary_context_window_tokens, enable_tools=EXCLUDED.enable_tools, request_info_enabled=EXCLUDED.request_info_enabled, image_generation=EXCLUDED.image_generation, video_generation=EXCLUDED.video_generation, auto_discover=EXCLUDED.auto_discover, paused=EXCLUDED.paused, allow_tools=EXCLUDED.allow_tools,
		reasoning_effort=EXCLUDED.reasoning_effort, system=EXCLUDED.system,
		extra_headers=CASE WHEN $22 THEN specialists.extra_headers ELSE EXCLUDED.extra_headers END,
		extra_params=EXCLUDED.extra_params, harness=EXCLUDED.harness, provider=EXCLUDED.provider
	RETURNING id, api_key, api_key_secret;`, userID, sp.Name, sp.Description, sp.BaseURL, toStore.APIKey, strings.TrimSpace(sp.APIKeySecret), sp.Model, sp.SummaryContextWindowTokens, sp.EnableTools, sp.RequestInfoEnabled, sp.ImageGeneration, sp.VideoGeneration, sp.AutoDiscover, sp.Paused, allow, sp.ReasoningEffort, sp.System, headers, params, harness, sp.Provider, preserveUnavailableCredentials)
	if err := row.Scan(&sp.ID, &sp.APIKey, &sp.APIKeySecret); err != nil {
		return persistence.Specialist{}, err
	}
	sp.UserID = userID
	if preserveUnavailableCredentials {
		display, _, err := s.GetForDisplay(ctx, userID, sp.Name)
		return display, err
	}
	return decryptSpecialistFromStore(s.codec, sp)
}

func (s *pgSpecStore) Delete(ctx context.Context, userID int64, name string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM specialists WHERE user_id=$1 AND name=$2`, userID, name)
	return err
}

func (s *pgSpecStore) SetPaused(ctx context.Context, userID int64, name string, id int64, paused bool) (bool, error) {
	result, err := s.pool.Exec(ctx, `UPDATE specialists SET paused=$1 WHERE user_id=$2 AND name=$3 AND id=$4`, paused, userID, name, id)
	return result.RowsAffected() == 1, err
}
