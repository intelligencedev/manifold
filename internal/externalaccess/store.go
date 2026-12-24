package externalaccess

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"manifold/internal/control"
	"manifold/internal/persistence/sqlite"
)

const (
	// DefaultPort is the fixed default loopback port for opt-in external access.
	DefaultPort = 41900
	// DefaultTokenTTL is the default credential lifetime when none is specified.
	DefaultTokenTTL = 90 * 24 * time.Hour
	// MaxTokenTTL caps token lifetimes so every credential has a bounded expiry.
	MaxTokenTTL = 365 * 24 * time.Hour
	// StoreFilename is the dedicated profile-owned authorization database,
	// intentionally separate from manifold.db so backup restores never revive revoked tokens.
	StoreFilename = "external-access.db"
)

// AccessConfig stores persistent external-gateway settings.
type AccessConfig struct {
	Enabled              bool      `json:"enabled"`
	Paused               bool      `json:"paused"`
	Port                 int       `json:"port"`
	ApprovedDBGeneration string    `json:"approved_db_generation"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// PrincipalRecord summarizes a principal and its credential metadata (never the secret).
type PrincipalRecord struct {
	ID            string         `json:"id"`
	Label         string         `json:"label"`
	Preset        Preset         `json:"preset"`
	Permissions   []Permission   `json:"permissions"`
	Grants        ResourceGrants `json:"grants"`
	GrantRevision uint64         `json:"grant_revision"`
	TokenLookupID string         `json:"token_lookup_id"`
	CreatedAt     time.Time      `json:"created_at"`
	ExpiresAt     time.Time      `json:"expires_at"`
	LastUsedAt    *time.Time     `json:"last_used_at,omitempty"`
	RevokedAt     *time.Time     `json:"revoked_at,omitempty"`
}

// CreateTokenInput describes a new external access credential to issue.
type CreateTokenInput struct {
	Label       string         `json:"label"`
	Preset      Preset         `json:"preset"`
	Permissions []Permission   `json:"permissions,omitempty"`
	Grants      ResourceGrants `json:"grants,omitempty"`
	TTLDays     int            `json:"ttl_days,omitempty"`
}

// CreatedToken returns the one-time plaintext token alongside its stored metadata.
type CreatedToken struct {
	Principal PrincipalRecord `json:"principal"`
	Token     string          `json:"token"`
}

// VerifiedToken is the authenticated identity returned by VerifyToken.
type VerifiedToken struct {
	Principal Principal
	LookupID  string
	ExpiresAt time.Time
}

// AuditEvent is a redacted operational record of an external request or admin action.
type AuditEvent struct {
	EventID        string    `json:"event_id"`
	OccurredAt     time.Time `json:"occurred_at"`
	PrincipalID    string    `json:"principal_id,omitempty"`
	PrincipalLabel string    `json:"principal_label,omitempty"`
	Operation      string    `json:"operation"`
	Transport      string    `json:"transport"`
	ResourceType   string    `json:"resource_type,omitempty"`
	ResourceID     string    `json:"resource_id,omitempty"`
	Decision       string    `json:"decision"`
	ResultCode     string    `json:"result_code"`
	DurationMs     int64     `json:"duration_ms"`
	CorrelationID  string    `json:"correlation_id,omitempty"`
}

// IdempotencyReceipt captures a previously completed mutating operation for replay.
type IdempotencyReceipt struct {
	RequestDigest string
	ResponseJSON  []byte
}

// Store owns the dedicated profile-local external-access.db SQLite database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// OpenStore initializes or opens the dedicated external-access.db security store.
func OpenStore(ctx context.Context, path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("externalaccess: store path is required")
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("externalaccess: create store dir: %w", err)
		}
	}
	db, err := sqlite.Open(ctx, sqlite.Config{
		Path:          path,
		BusyTimeoutMs: sqlite.DefaultBusyTimeoutMs,
		WAL:           path != ":memory:",
		MaxOpenConns:  1,
	})
	if err != nil {
		return nil, fmt.Errorf("externalaccess: open store: %w", err)
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		_ = os.Chmod(path, 0o600)
	}
	s := &Store{db: db, now: time.Now}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the underlying SQLite connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS access_configuration (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	enabled INTEGER NOT NULL DEFAULT 0,
	paused INTEGER NOT NULL DEFAULT 0,
	port INTEGER NOT NULL DEFAULT 41900,
	approved_db_generation TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS principals (
	id TEXT PRIMARY KEY,
	label TEXT NOT NULL,
	preset TEXT NOT NULL,
	permissions_json TEXT NOT NULL,
	grants_json TEXT NOT NULL,
	grant_revision INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	revoked_at TEXT
);

CREATE TABLE IF NOT EXISTS tokens (
	lookup_id TEXT PRIMARY KEY,
	principal_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
	secret_hash TEXT NOT NULL,
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	last_used_at TEXT,
	revoked_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_tokens_principal ON tokens(principal_id);

CREATE TABLE IF NOT EXISTS idempotency_receipts (
	principal_id TEXT NOT NULL,
	operation TEXT NOT NULL,
	idempotency_key TEXT NOT NULL,
	request_digest TEXT NOT NULL,
	response_json TEXT NOT NULL,
	created_at TEXT NOT NULL,
	PRIMARY KEY (principal_id, operation, idempotency_key)
);

CREATE TABLE IF NOT EXISTS audit_events (
	event_id TEXT PRIMARY KEY,
	occurred_at TEXT NOT NULL,
	principal_id TEXT NOT NULL DEFAULT '',
	principal_label TEXT NOT NULL DEFAULT '',
	operation TEXT NOT NULL,
	transport TEXT NOT NULL,
	resource_type TEXT NOT NULL DEFAULT '',
	resource_id TEXT NOT NULL DEFAULT '',
	decision TEXT NOT NULL,
	result_code TEXT NOT NULL,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	correlation_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_audit_occurred ON audit_events(occurred_at DESC);
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("externalaccess: migrate schema: %w", err)
	}
	nowStr := s.now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
INSERT OR IGNORE INTO access_configuration (id, enabled, paused, port, approved_db_generation, updated_at)
VALUES (1, 0, 0, ?, '', ?)`, DefaultPort, nowStr)
	if err != nil {
		return fmt.Errorf("externalaccess: seed configuration: %w", err)
	}
	return s.migrateExtended(ctx)
}

// GetConfig returns the current persisted external-access configuration.
func (s *Store) GetConfig(ctx context.Context) (AccessConfig, error) {
	var cfg AccessConfig
	var enabledInt, pausedInt int
	var updatedStr string
	err := s.db.QueryRowContext(ctx, `
SELECT enabled, paused, port, approved_db_generation, updated_at
FROM access_configuration WHERE id = 1`).Scan(
		&enabledInt, &pausedInt, &cfg.Port, &cfg.ApprovedDBGeneration, &updatedStr,
	)
	if err != nil {
		return AccessConfig{}, fmt.Errorf("externalaccess: get config: %w", err)
	}
	cfg.Enabled = enabledInt != 0
	cfg.Paused = pausedInt != 0
	cfg.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedStr)
	return cfg, nil
}

// ReconcileDBGeneration verifies that the active application DB generation matches
// the last desktop-approved generation. On mismatch (restore or rollback), external
// access is automatically disabled until explicitly reauthorized in the desktop UI.
func (s *Store) ReconcileDBGeneration(ctx context.Context, activeGeneration string) (disabled bool, err error) {
	cfg, err := s.GetConfig(ctx)
	if err != nil {
		return false, err
	}
	activeGeneration = normalizeGeneration(activeGeneration)
	if cfg.ApprovedDBGeneration == "" {
		// Record initial generation without enabling access.
		_, err = s.db.ExecContext(ctx, `
UPDATE access_configuration SET approved_db_generation = ?, updated_at = ? WHERE id = 1`,
			activeGeneration, s.now().UTC().Format(time.RFC3339Nano))
		return false, err
	}
	if cfg.ApprovedDBGeneration == activeGeneration {
		return false, nil
	}
	// Generation changed (restore/rollback): force-disable external access.
	nowStr := s.now().UTC().Format(time.RFC3339Nano)
	_, err = s.db.ExecContext(ctx, `
UPDATE access_configuration SET enabled = 0, paused = 1, updated_at = ? WHERE id = 1`, nowStr)
	if err != nil {
		return false, fmt.Errorf("externalaccess: disable on generation mismatch: %w", err)
	}
	_ = s.RevokePendingApprovals(ctx, "")
	_ = s.RecordAudit(ctx, AuditEvent{
		Operation:    "system.db_generation_mismatch",
		Transport:    "lifecycle",
		ResourceType: "database",
		ResourceID:   activeGeneration,
		Decision:     "disabled",
		ResultCode:   "reauthorization_required",
	})
	return true, nil
}

// UpdateConfig persists desktop-initiated external access configuration changes.
func (s *Store) UpdateConfig(ctx context.Context, enabled, paused bool, port int, activeGeneration string) (AccessConfig, error) {
	if port < 1024 || port > 65535 {
		return AccessConfig{}, control.NewError(control.CodeValidationFailed, "port must be between 1024 and 65535", nil)
	}
	now := s.now().UTC()
	gen := normalizeGeneration(activeGeneration)
	enabledInt := boolToInt(enabled)
	pausedInt := boolToInt(paused)
	if enabled {
		// Explicit desktop enablement approves the active DB generation.
		_, err := s.db.ExecContext(ctx, `
UPDATE access_configuration
SET enabled = ?, paused = ?, port = ?, approved_db_generation = ?, updated_at = ?
WHERE id = 1`, enabledInt, pausedInt, port, gen, now.Format(time.RFC3339Nano))
		if err != nil {
			return AccessConfig{}, fmt.Errorf("externalaccess: update config: %w", err)
		}
	} else {
		_, err := s.db.ExecContext(ctx, `
UPDATE access_configuration
SET enabled = ?, paused = ?, port = ?, updated_at = ?
WHERE id = 1`, enabledInt, pausedInt, port, now.Format(time.RFC3339Nano))
		if err != nil {
			return AccessConfig{}, fmt.Errorf("externalaccess: update config: %w", err)
		}
	}
	return s.GetConfig(ctx)
}

// CreateToken issues a new principal and opaque bearer credential, returning plaintext once.
func (s *Store) CreateToken(ctx context.Context, in CreateTokenInput) (CreatedToken, error) {
	label := strings.TrimSpace(in.Label)
	if label == "" || len(label) > 80 {
		return CreatedToken{}, control.NewError(control.CodeValidationFailed, "token label must be 1 to 80 characters", nil)
	}
	preset := in.Preset
	if preset == "" {
		preset = PresetObserver
	}
	var perms []Permission
	if preset == PresetCustom {
		var ok bool
		perms, ok = ValidatePermissions(in.Permissions)
		if !ok {
			return CreatedToken{}, control.NewError(control.CodeValidationFailed, "at least one valid permission is required", nil)
		}
	} else {
		var ok bool
		perms, ok = PermissionsForPreset(preset)
		if !ok {
			return CreatedToken{}, control.NewError(control.CodeValidationFailed, "unknown permission preset", nil)
		}
	}

	ttl := DefaultTokenTTL
	if in.TTLDays > 0 {
		ttl = time.Duration(in.TTLDays) * 24 * time.Hour
	}
	if ttl <= 0 || ttl > MaxTokenTTL {
		return CreatedToken{}, control.NewError(control.CodeValidationFailed, "token TTL must be between 1 and 365 days", nil)
	}

	gen, err := GenerateToken()
	if err != nil {
		return CreatedToken{}, err
	}
	now := s.now().UTC()
	expiresAt := now.Add(ttl)
	principalID := "prn_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]

	permsJSON, err := json.Marshal(perms)
	if err != nil {
		return CreatedToken{}, err
	}
	grantsJSON, err := json.Marshal(in.Grants)
	if err != nil {
		return CreatedToken{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return CreatedToken{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
INSERT INTO principals (id, label, preset, permissions_json, grants_json, grant_revision, created_at)
VALUES (?, ?, ?, ?, ?, 1, ?)`,
		principalID, label, string(preset), string(permsJSON), string(grantsJSON), now.Format(time.RFC3339Nano),
	); err != nil {
		return CreatedToken{}, fmt.Errorf("externalaccess: insert principal: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
INSERT INTO tokens (lookup_id, principal_id, secret_hash, created_at, expires_at)
VALUES (?, ?, ?, ?, ?)`,
		gen.LookupID, principalID, gen.SecretHash, now.Format(time.RFC3339Nano), expiresAt.Format(time.RFC3339Nano),
	); err != nil {
		return CreatedToken{}, fmt.Errorf("externalaccess: insert token: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return CreatedToken{}, err
	}

	_ = s.RecordAudit(ctx, AuditEvent{
		PrincipalID:    principalID,
		PrincipalLabel: label,
		Operation:      "admin.token.create",
		Transport:      "desktop",
		ResourceType:   "principal",
		ResourceID:     principalID,
		Decision:       "allow",
		ResultCode:     "ok",
	})

	return CreatedToken{
		Principal: PrincipalRecord{
			ID:            principalID,
			Label:         label,
			Preset:        preset,
			Permissions:   perms,
			Grants:        in.Grants,
			GrantRevision: 1,
			TokenLookupID: gen.LookupID,
			CreatedAt:     now,
			ExpiresAt:     expiresAt,
		},
		Token: gen.Plaintext,
	}, nil
}

// ListPrincipals returns all principals and token metadata (never secrets).
func (s *Store) ListPrincipals(ctx context.Context) ([]PrincipalRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT p.id, p.label, p.preset, p.permissions_json, p.grants_json, p.grant_revision,
       p.created_at, p.revoked_at, t.lookup_id, t.expires_at, t.last_used_at
FROM principals p
JOIN tokens t ON t.principal_id = p.id
ORDER BY p.created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("externalaccess: list principals: %w", err)
	}
	defer rows.Close()

	out := make([]PrincipalRecord, 0)
	for rows.Next() {
		var rec PrincipalRecord
		var presetStr, permsStr, grantsStr, createdStr, expiresStr string
		var revokedStr, lastUsedStr sql.NullString
		if err := rows.Scan(
			&rec.ID, &rec.Label, &presetStr, &permsStr, &grantsStr, &rec.GrantRevision,
			&createdStr, &revokedStr, &rec.TokenLookupID, &expiresStr, &lastUsedStr,
		); err != nil {
			return nil, err
		}
		rec.Preset = Preset(presetStr)
		_ = json.Unmarshal([]byte(permsStr), &rec.Permissions)
		_ = json.Unmarshal([]byte(grantsStr), &rec.Grants)
		rec.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdStr)
		rec.ExpiresAt, _ = time.Parse(time.RFC3339Nano, expiresStr)
		if revokedStr.Valid && revokedStr.String != "" {
			if ts, err := time.Parse(time.RFC3339Nano, revokedStr.String); err == nil {
				rec.RevokedAt = &ts
			}
		}
		if lastUsedStr.Valid && lastUsedStr.String != "" {
			if ts, err := time.Parse(time.RFC3339Nano, lastUsedStr.String); err == nil {
				rec.LastUsedAt = &ts
			}
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// RevokePrincipal immediately revokes a principal and its credentials.
func (s *Store) RevokePrincipal(ctx context.Context, principalID string) error {
	principalID = strings.TrimSpace(principalID)
	if principalID == "" {
		return control.NewError(control.CodeInvalidRequest, "principal id is required", nil)
	}
	nowStr := s.now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
UPDATE principals SET revoked_at = COALESCE(revoked_at, ?), grant_revision = grant_revision + 1
WHERE id = ?`, nowStr, principalID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return control.NewError(control.CodeNotFound, "token not found", nil)
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE tokens SET revoked_at = COALESCE(revoked_at, ?) WHERE principal_id = ?`, nowStr, principalID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_ = s.RevokePendingApprovals(ctx, principalID)
	_ = s.RecordAudit(ctx, AuditEvent{
		PrincipalID:  principalID,
		Operation:    "admin.token.revoke",
		Transport:    "desktop",
		ResourceType: "principal",
		ResourceID:   principalID,
		Decision:     "allow",
		ResultCode:   "ok",
	})
	return nil
}

// VerifyToken authenticates a presented opaque bearer token against active, unrevoked, unexpired records.
func (s *Store) VerifyToken(ctx context.Context, rawToken string) (*VerifiedToken, error) {
	cfg, err := s.GetConfig(ctx)
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "external access unavailable", err)
	}
	if !cfg.Enabled || cfg.Paused {
		return nil, control.NewError(control.CodeUnauthenticated, "external access is paused or disabled", nil)
	}

	lookupID, secret, err := ParseToken(rawToken)
	if err != nil {
		return nil, control.NewError(control.CodeUnauthenticated, "invalid bearer token", nil)
	}

	var secretHash, expiresStr string
	var tokenRevoked, principalRevoked sql.NullString
	var principal Principal
	var presetStr, permsStr, grantsStr string
	err = s.db.QueryRowContext(ctx, `
SELECT t.secret_hash, t.expires_at, t.revoked_at,
       p.id, p.label, p.preset, p.permissions_json, p.grants_json, p.grant_revision, p.revoked_at
FROM tokens t
JOIN principals p ON p.id = t.principal_id
WHERE t.lookup_id = ?`, lookupID).Scan(
		&secretHash, &expiresStr, &tokenRevoked,
		&principal.ID, &principal.Label, &presetStr, &permsStr, &grantsStr, &principal.GrantRevision, &principalRevoked,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, control.NewError(control.CodeUnauthenticated, "invalid bearer token", nil)
	}
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "token verification failed", err)
	}
	if !VerifySecret(secret, secretHash) {
		return nil, control.NewError(control.CodeUnauthenticated, "invalid bearer token", nil)
	}
	if (tokenRevoked.Valid && tokenRevoked.String != "") || (principalRevoked.Valid && principalRevoked.String != "") {
		return nil, control.NewError(control.CodeUnauthenticated, "token has been revoked", nil)
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, expiresStr)
	if err != nil || !s.now().UTC().Before(expiresAt) {
		return nil, control.NewError(control.CodeUnauthenticated, "token has expired", nil)
	}

	principal.Preset = Preset(presetStr)
	_ = json.Unmarshal([]byte(permsStr), &principal.Permissions)
	_ = json.Unmarshal([]byte(grantsStr), &principal.Grants)

	_, _ = s.db.ExecContext(ctx, `UPDATE tokens SET last_used_at = ? WHERE lookup_id = ?`,
		s.now().UTC().Format(time.RFC3339Nano), lookupID)

	return &VerifiedToken{
		Principal: principal,
		LookupID:  lookupID,
		ExpiresAt: expiresAt,
	}, nil
}

// LookupReceipt retrieves a prior idempotency receipt for (principal, operation, key).
func (s *Store) LookupReceipt(ctx context.Context, principalID, operation, key string) (*IdempotencyReceipt, error) {
	if strings.TrimSpace(key) == "" {
		return nil, nil
	}
	var rec IdempotencyReceipt
	var respStr string
	err := s.db.QueryRowContext(ctx, `
SELECT request_digest, response_json
FROM idempotency_receipts
WHERE principal_id = ? AND operation = ? AND idempotency_key = ?`,
		principalID, operation, key,
	).Scan(&rec.RequestDigest, &respStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.ResponseJSON = []byte(respStr)
	return &rec, nil
}

// SaveReceipt records an idempotency receipt after a successful mutation.
func (s *Store) SaveReceipt(ctx context.Context, principalID, operation, key, digest string, responseJSON []byte) error {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
INSERT OR IGNORE INTO idempotency_receipts (principal_id, operation, idempotency_key, request_digest, response_json, created_at)
VALUES (?, ?, ?, ?, ?, ?)`,
		principalID, operation, key, digest, string(responseJSON), s.now().UTC().Format(time.RFC3339Nano),
	)
	return err
}

// RecordAudit writes a redacted operational audit event.
func (s *Store) RecordAudit(ctx context.Context, ev AuditEvent) error {
	if s == nil || s.db == nil {
		return nil
	}
	if ev.EventID == "" {
		ev.EventID = uuid.NewString()
	}
	if ev.OccurredAt.IsZero() {
		ev.OccurredAt = s.now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO audit_events (
	event_id, occurred_at, principal_id, principal_label, operation, transport,
	resource_type, resource_id, decision, result_code, duration_ms, correlation_id
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.EventID, ev.OccurredAt.UTC().Format(time.RFC3339Nano),
		ev.PrincipalID, ev.PrincipalLabel, ev.Operation, ev.Transport,
		ev.ResourceType, ev.ResourceID, ev.Decision, ev.ResultCode, ev.DurationMs, ev.CorrelationID,
	)
	return err
}

// ListAudit returns recent redacted audit events in reverse chronological order.
func (s *Store) ListAudit(ctx context.Context, limit int) ([]AuditEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT event_id, occurred_at, principal_id, principal_label, operation, transport,
       resource_type, resource_id, decision, result_code, duration_ms, correlation_id
FROM audit_events
ORDER BY occurred_at DESC
LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("externalaccess: list audit: %w", err)
	}
	defer rows.Close()

	out := make([]AuditEvent, 0)
	for rows.Next() {
		var ev AuditEvent
		var occurredStr string
		if err := rows.Scan(
			&ev.EventID, &occurredStr, &ev.PrincipalID, &ev.PrincipalLabel, &ev.Operation, &ev.Transport,
			&ev.ResourceType, &ev.ResourceID, &ev.Decision, &ev.ResultCode, &ev.DurationMs, &ev.CorrelationID,
		); err != nil {
			return nil, err
		}
		ev.OccurredAt, _ = time.Parse(time.RFC3339Nano, occurredStr)
		out = append(out, ev)
	}
	return out, rows.Err()
}

func normalizeGeneration(gen string) string {
	gen = strings.TrimSpace(gen)
	if gen == "" {
		return "manifold.db"
	}
	return gen
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
