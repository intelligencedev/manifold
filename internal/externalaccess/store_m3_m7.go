package externalaccess

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"manifold/internal/agent/inputrequest"
	"manifold/internal/control"
)

// ApprovalState captures the lifecycle state machine of an async desktop approval transaction.
type ApprovalState string

const (
	ApprovalPending    ApprovalState = "pending"
	ApprovalApproved   ApprovalState = "approved"
	ApprovalExecuting  ApprovalState = "executing"
	ApprovalCommitted  ApprovalState = "committed"
	ApprovalFailed     ApprovalState = "failed"
	ApprovalDenied     ApprovalState = "denied"
	ApprovalExpired    ApprovalState = "expired"
	ApprovalRevoked    ApprovalState = "revoked"
	ApprovalSuperseded ApprovalState = "superseded"
)

const DefaultApprovalTTL = 5 * time.Minute

// RunOwnership binds a durable run to the external principal and immutable grant snapshot.
type RunOwnership struct {
	RunID         string         `json:"run_id"`
	PrincipalID   string         `json:"principal_id"`
	PrincipalName string         `json:"principal_label"`
	TargetType    string         `json:"target_type"`
	TargetName    string         `json:"target_name"`
	SessionID     string         `json:"session_id"`
	ProjectID     string         `json:"project_id"`
	GrantRevision uint64         `json:"grant_revision"`
	Permissions   []Permission   `json:"permissions"`
	Grants        ResourceGrants `json:"grants"`
	Status        string         `json:"status"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

// PendingInputRecord is the authoritative classification store for external input requests.
type PendingInputRecord struct {
	RequestID   string            `json:"request_id"`
	RunID       string            `json:"run_id"`
	PrincipalID string            `json:"principal_id"`
	Kind        inputrequest.Kind `json:"kind"`
	State       string            `json:"state"`
	CreatedAt   time.Time         `json:"created_at"`
	ExpiresAt   time.Time         `json:"expires_at"`
	AnsweredAt  *time.Time        `json:"answered_at,omitempty"`
}

// ApprovalRecord tracks one single-use human approval transaction.
type ApprovalRecord struct {
	ApprovalID       string          `json:"approval_id"`
	PrincipalID      string          `json:"principal_id"`
	PrincipalLabel   string          `json:"principal_label"`
	Operation        string          `json:"operation"`
	ResourceType     string          `json:"resource_type,omitempty"`
	ResourceID       string          `json:"resource_id,omitempty"`
	Summary          string          `json:"summary"`
	RequestDigest    string          `json:"request_digest"`
	ExpectedRevision uint64          `json:"expected_revision,omitempty"`
	PayloadJSON      json.RawMessage `json:"-"`
	State            ApprovalState   `json:"state"`
	ResultJSON       json.RawMessage `json:"result,omitempty"`
	ErrorMessage     string          `json:"error,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
	ExpiresAt        time.Time       `json:"expires_at"`
	DecidedAt        *time.Time      `json:"decided_at,omitempty"`
	ExecutedAt       *time.Time      `json:"executed_at,omitempty"`
}

// SecretBinding records desktop-approved authorization to send a named secret to an origin.
type SecretBinding struct {
	SecretName    string    `json:"secret_name"`
	Purpose       string    `json:"purpose"`
	AllowedOrigin string    `json:"allowed_origin"`
	ApprovedBy    string    `json:"approved_by"`
	ApprovedAt    time.Time `json:"approved_at"`
}

func (s *Store) migrateExtended(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS external_runs (
	run_id TEXT PRIMARY KEY,
	principal_id TEXT NOT NULL,
	principal_label TEXT NOT NULL DEFAULT '',
	target_type TEXT NOT NULL DEFAULT 'agent',
	target_name TEXT NOT NULL DEFAULT '',
	session_id TEXT NOT NULL DEFAULT '',
	project_id TEXT NOT NULL DEFAULT '',
	grant_revision INTEGER NOT NULL DEFAULT 1,
	permissions_json TEXT NOT NULL DEFAULT '[]',
	grants_json TEXT NOT NULL DEFAULT '{}',
	status TEXT NOT NULL DEFAULT 'queued',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ext_runs_principal ON external_runs(principal_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ext_runs_session ON external_runs(principal_id, session_id);

CREATE TABLE IF NOT EXISTS external_input_requests (
	request_id TEXT PRIMARY KEY,
	run_id TEXT NOT NULL,
	principal_id TEXT NOT NULL,
	request_kind TEXT NOT NULL DEFAULT '',
	state TEXT NOT NULL DEFAULT 'pending',
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	answered_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_ext_inputs_run ON external_input_requests(run_id, principal_id);

CREATE TABLE IF NOT EXISTS approvals (
	approval_id TEXT PRIMARY KEY,
	principal_id TEXT NOT NULL,
	principal_label TEXT NOT NULL DEFAULT '',
	operation TEXT NOT NULL,
	resource_type TEXT NOT NULL DEFAULT '',
	resource_id TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL,
	request_digest TEXT NOT NULL,
	expected_revision INTEGER NOT NULL DEFAULT 0,
	payload_json TEXT NOT NULL,
	state TEXT NOT NULL DEFAULT 'pending',
	result_json TEXT NOT NULL DEFAULT '',
	error_message TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	decided_at TEXT,
	executed_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_approvals_state ON approvals(state, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_approvals_principal ON approvals(principal_id, created_at DESC);

CREATE TABLE IF NOT EXISTS secret_bindings (
	secret_name TEXT NOT NULL,
	purpose TEXT NOT NULL,
	allowed_origin TEXT NOT NULL,
	approved_by TEXT NOT NULL DEFAULT 'desktop',
	approved_at TEXT NOT NULL,
	PRIMARY KEY (secret_name, purpose, allowed_origin)
);
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("externalaccess: migrate extended tables: %w", err)
	}
	return nil
}

// RecordRun persists principal ownership and the immutable grant snapshot for a durable run.
func (s *Store) RecordRun(ctx context.Context, rec RunOwnership) error {
	now := s.now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = now
	}
	permsJSON, _ := json.Marshal(rec.Permissions)
	grantsJSON, _ := json.Marshal(rec.Grants)
	_, err := s.db.ExecContext(ctx, `
INSERT OR REPLACE INTO external_runs (
	run_id, principal_id, principal_label, target_type, target_name, session_id, project_id,
	grant_revision, permissions_json, grants_json, status, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.RunID, rec.PrincipalID, rec.PrincipalName, rec.TargetType, rec.TargetName,
		rec.SessionID, rec.ProjectID, rec.GrantRevision, string(permsJSON), string(grantsJSON),
		rec.Status, rec.CreatedAt.UTC().Format(time.RFC3339Nano), rec.UpdatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

// GetRunOwner verifies that principalID owns runID and returns the persisted ownership record.
func (s *Store) GetRunOwner(ctx context.Context, principalID, runID string) (*RunOwnership, error) {
	var rec RunOwnership
	var permsStr, grantsStr, createdStr, updatedStr string
	err := s.db.QueryRowContext(ctx, `
SELECT run_id, principal_id, principal_label, target_type, target_name, session_id, project_id,
       grant_revision, permissions_json, grants_json, status, created_at, updated_at
FROM external_runs WHERE run_id = ?`, runID).Scan(
		&rec.RunID, &rec.PrincipalID, &rec.PrincipalName, &rec.TargetType, &rec.TargetName,
		&rec.SessionID, &rec.ProjectID, &rec.GrantRevision, &permsStr, &grantsStr,
		&rec.Status, &createdStr, &updatedStr,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, control.NewError(control.CodeNotFound, "run not found", nil)
	}
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not query run ownership", err)
	}
	if rec.PrincipalID != principalID {
		return nil, control.NewError(control.CodeNotFound, "run not found", nil)
	}
	_ = json.Unmarshal([]byte(permsStr), &rec.Permissions)
	_ = json.Unmarshal([]byte(grantsStr), &rec.Grants)
	rec.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdStr)
	rec.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedStr)
	return &rec, nil
}

// ListPrincipalRuns lists runs owned exclusively by principalID.
func (s *Store) ListPrincipalRuns(ctx context.Context, principalID string, limit int) ([]RunOwnership, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT run_id, principal_id, principal_label, target_type, target_name, session_id, project_id,
       grant_revision, permissions_json, grants_json, status, created_at, updated_at
FROM external_runs
WHERE principal_id = ?
ORDER BY created_at DESC
LIMIT ?`, principalID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]RunOwnership, 0)
	for rows.Next() {
		var rec RunOwnership
		var permsStr, grantsStr, createdStr, updatedStr string
		if err := rows.Scan(
			&rec.RunID, &rec.PrincipalID, &rec.PrincipalName, &rec.TargetType, &rec.TargetName,
			&rec.SessionID, &rec.ProjectID, &rec.GrantRevision, &permsStr, &grantsStr,
			&rec.Status, &createdStr, &updatedStr,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(permsStr), &rec.Permissions)
		_ = json.Unmarshal([]byte(grantsStr), &rec.Grants)
		rec.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdStr)
		rec.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedStr)
		out = append(out, rec)
	}
	return out, rows.Err()
}

// PrincipalOwnsSession reports whether sessionID belongs to principalID.
func (s *Store) PrincipalOwnsSession(ctx context.Context, principalID, sessionID string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(1) FROM external_runs WHERE principal_id = ? AND session_id = ?`,
		principalID, sessionID,
	).Scan(&count)
	return count > 0, err
}

// UpdateRunStatus refreshes the cached status of an externally owned run.
func (s *Store) UpdateRunStatus(ctx context.Context, runID, status string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE external_runs SET status = ?, updated_at = ? WHERE run_id = ?`,
		status, s.now().UTC().Format(time.RFC3339Nano), runID)
	return err
}

// ActiveRunCount counts non-terminal runs owned by principalID.
func (s *Store) ActiveRunCount(ctx context.Context, principalID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(1) FROM external_runs
WHERE principal_id = ? AND status IN ('queued', 'running', 'waiting')`,
		principalID,
	).Scan(&n)
	return n, err
}

// ActivePrincipalRunIDs returns non-terminal run IDs owned by principalID (for revocation cancellation).
func (s *Store) ActivePrincipalRunIDs(ctx context.Context, principalID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT run_id FROM external_runs
WHERE principal_id = ? AND status IN ('queued', 'running', 'waiting')`,
		principalID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RegisterInputRequest records an authoritative server-classified pending input request.
func (s *Store) RegisterInputRequest(ctx context.Context, rec PendingInputRecord) error {
	now := s.now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.ExpiresAt.IsZero() {
		rec.ExpiresAt = now.Add(15 * time.Minute)
	}
	if rec.State == "" {
		rec.State = "pending"
	}
	_, err := s.db.ExecContext(ctx, `
INSERT OR REPLACE INTO external_input_requests (
	request_id, run_id, principal_id, request_kind, state, created_at, expires_at
) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		rec.RequestID, rec.RunID, rec.PrincipalID, string(rec.Kind), rec.State,
		rec.CreatedAt.UTC().Format(time.RFC3339Nano), rec.ExpiresAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

// ValidateAndClaimClarification atomically verifies ownership, pending state, expiry,
// and that the request is strictly classified as KindClarification (never human_approval or legacy).
func (s *Store) ValidateAndClaimClarification(ctx context.Context, principalID, runID, requestID string) error {
	var owner, recRunID, kindStr, state, expiresStr string
	err := s.db.QueryRowContext(ctx, `
SELECT principal_id, run_id, request_kind, state, expires_at
FROM external_input_requests WHERE request_id = ?`, requestID).Scan(
		&owner, &recRunID, &kindStr, &state, &expiresStr,
	)
	if errors.Is(err, sql.ErrNoRows) {
		// Unknown or legacy unclassified input requests default strictly to desktop-only.
		return control.NewError(control.CodePermissionDenied, "input request is desktop-only or unknown", nil)
	}
	if err != nil {
		return control.NewError(control.CodeServiceUnavailable, "could not verify input request", err)
	}
	if owner != principalID || recRunID != runID {
		return control.NewError(control.CodeNotFound, "input request not found for this run", nil)
	}
	req := inputrequest.Request{Kind: inputrequest.Kind(kindStr)}
	if !req.IsExternallyAnswerable() {
		return control.NewError(control.CodePermissionDenied, "security approvals can only be answered in the Manifold desktop app", nil)
	}
	if state != "pending" {
		return control.NewError(control.CodeRevisionConflict, "input request is no longer pending", nil)
	}
	expiresAt, _ := time.Parse(time.RFC3339Nano, expiresStr)
	if !expiresAt.IsZero() && !s.now().UTC().Before(expiresAt) {
		_, _ = s.db.ExecContext(ctx, `UPDATE external_input_requests SET state = 'expired' WHERE request_id = ?`, requestID)
		return control.NewError(control.CodeRevisionConflict, "input request has expired", nil)
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE external_input_requests
SET state = 'answered', answered_at = ?
WHERE request_id = ? AND state = 'pending'`,
		s.now().UTC().Format(time.RFC3339Nano), requestID,
	)
	if err != nil {
		return control.NewError(control.CodeServiceUnavailable, "could not claim clarification", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return control.NewError(control.CodeRevisionConflict, "input request was already answered", nil)
	}
	return nil
}

// CreateApproval stores a new single-use async human approval transaction.
func (s *Store) CreateApproval(ctx context.Context, rec ApprovalRecord) (ApprovalRecord, error) {
	now := s.now().UTC()
	if rec.ApprovalID == "" {
		rec.ApprovalID = "apr_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	}
	rec.State = ApprovalPending
	rec.CreatedAt = now
	if rec.ExpiresAt.IsZero() {
		rec.ExpiresAt = now.Add(DefaultApprovalTTL)
	}
	if len(rec.PayloadJSON) == 0 {
		rec.PayloadJSON = json.RawMessage(`{}`)
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO approvals (
	approval_id, principal_id, principal_label, operation, resource_type, resource_id,
	summary, request_digest, expected_revision, payload_json, state, created_at, expires_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ApprovalID, rec.PrincipalID, rec.PrincipalLabel, rec.Operation,
		rec.ResourceType, rec.ResourceID, rec.Summary, rec.RequestDigest,
		rec.ExpectedRevision, string(rec.PayloadJSON), string(rec.State),
		rec.CreatedAt.Format(time.RFC3339Nano), rec.ExpiresAt.Format(time.RFC3339Nano),
	)
	if err != nil {
		return ApprovalRecord{}, fmt.Errorf("externalaccess: create approval: %w", err)
	}
	return rec, nil
}

// GetApproval returns an approval transaction, enforcing principal ownership when principalID != "".
func (s *Store) GetApproval(ctx context.Context, approvalID, principalID string) (*ApprovalRecord, error) {
	var rec ApprovalRecord
	var payloadStr, stateStr, resultStr, createdStr, expiresStr string
	var decidedStr, executedStr sql.NullString
	err := s.db.QueryRowContext(ctx, `
SELECT approval_id, principal_id, principal_label, operation, resource_type, resource_id,
       summary, request_digest, expected_revision, payload_json, state, result_json,
       error_message, created_at, expires_at, decided_at, executed_at
FROM approvals WHERE approval_id = ?`, approvalID).Scan(
		&rec.ApprovalID, &rec.PrincipalID, &rec.PrincipalLabel, &rec.Operation,
		&rec.ResourceType, &rec.ResourceID, &rec.Summary, &rec.RequestDigest,
		&rec.ExpectedRevision, &payloadStr, &stateStr, &resultStr,
		&rec.ErrorMessage, &createdStr, &expiresStr, &decidedStr, &executedStr,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, control.NewError(control.CodeNotFound, "approval not found", nil)
	}
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not load approval", err)
	}
	if principalID != "" && rec.PrincipalID != principalID {
		return nil, control.NewError(control.CodeNotFound, "approval not found", nil)
	}
	rec.PayloadJSON = json.RawMessage(payloadStr)
	rec.State = ApprovalState(stateStr)
	if resultStr != "" {
		rec.ResultJSON = json.RawMessage(resultStr)
	}
	rec.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdStr)
	rec.ExpiresAt, _ = time.Parse(time.RFC3339Nano, expiresStr)
	if decidedStr.Valid && decidedStr.String != "" {
		if ts, err := time.Parse(time.RFC3339Nano, decidedStr.String); err == nil {
			rec.DecidedAt = &ts
		}
	}
	if executedStr.Valid && executedStr.String != "" {
		if ts, err := time.Parse(time.RFC3339Nano, executedStr.String); err == nil {
			rec.ExecutedAt = &ts
		}
	}
	if rec.State == ApprovalPending && !s.now().UTC().Before(rec.ExpiresAt) {
		_, _ = s.db.ExecContext(ctx, `UPDATE approvals SET state = 'expired' WHERE approval_id = ? AND state = 'pending'`, approvalID)
		rec.State = ApprovalExpired
	}
	return &rec, nil
}

// ListApprovals returns recent approval transactions for the desktop Settings UI.
func (s *Store) ListApprovals(ctx context.Context, limit int) ([]ApprovalRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	nowStr := s.now().UTC().Format(time.RFC3339Nano)
	_, _ = s.db.ExecContext(ctx, `UPDATE approvals SET state = 'expired' WHERE state = 'pending' AND expires_at <= ?`, nowStr)

	rows, err := s.db.QueryContext(ctx, `
SELECT approval_id, principal_id, principal_label, operation, resource_type, resource_id,
       summary, request_digest, expected_revision, payload_json, state, result_json,
       error_message, created_at, expires_at, decided_at, executed_at
FROM approvals
ORDER BY created_at DESC
LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ApprovalRecord, 0)
	for rows.Next() {
		var rec ApprovalRecord
		var payloadStr, stateStr, resultStr, createdStr, expiresStr string
		var decidedStr, executedStr sql.NullString
		if err := rows.Scan(
			&rec.ApprovalID, &rec.PrincipalID, &rec.PrincipalLabel, &rec.Operation,
			&rec.ResourceType, &rec.ResourceID, &rec.Summary, &rec.RequestDigest,
			&rec.ExpectedRevision, &payloadStr, &stateStr, &resultStr,
			&rec.ErrorMessage, &createdStr, &expiresStr, &decidedStr, &executedStr,
		); err != nil {
			return nil, err
		}
		rec.PayloadJSON = json.RawMessage(payloadStr)
		rec.State = ApprovalState(stateStr)
		if resultStr != "" {
			rec.ResultJSON = json.RawMessage(resultStr)
		}
		rec.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdStr)
		rec.ExpiresAt, _ = time.Parse(time.RFC3339Nano, expiresStr)
		if decidedStr.Valid && decidedStr.String != "" {
			if ts, err := time.Parse(time.RFC3339Nano, decidedStr.String); err == nil {
				rec.DecidedAt = &ts
			}
		}
		if executedStr.Valid && executedStr.String != "" {
			if ts, err := time.Parse(time.RFC3339Nano, executedStr.String); err == nil {
				rec.ExecutedAt = &ts
			}
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ClaimApprovalForExecution atomically transitions a valid, unexpired pending approval
// for an active (unrevoked) principal into `executing`.
func (s *Store) ClaimApprovalForExecution(ctx context.Context, approvalID string) (*ApprovalRecord, error) {
	rec, err := s.GetApproval(ctx, approvalID, "")
	if err != nil {
		return nil, err
	}
	if rec.State != ApprovalPending {
		return nil, control.NewError(control.CodeRevisionConflict, "approval is "+string(rec.State)+", not pending", nil)
	}
	// Verify principal has not been revoked in the meantime.
	var revoked sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT revoked_at FROM principals WHERE id = ?`, rec.PrincipalID).Scan(&revoked); err != nil {
		return nil, control.NewError(control.CodePermissionDenied, "principal no longer exists", err)
	}
	if revoked.Valid && revoked.String != "" {
		_, _ = s.db.ExecContext(ctx, `UPDATE approvals SET state = 'revoked' WHERE approval_id = ?`, approvalID)
		return nil, control.NewError(control.CodePermissionDenied, "principal has been revoked", nil)
	}

	nowStr := s.now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `
UPDATE approvals SET state = 'executing', decided_at = ?
WHERE approval_id = ? AND state = 'pending' AND expires_at > ?`,
		nowStr, approvalID, nowStr,
	)
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not claim approval", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, control.NewError(control.CodeRevisionConflict, "approval already claimed or expired", nil)
	}
	rec.State = ApprovalExecuting
	return rec, nil
}

// CompleteApproval finalizes an executing approval as committed or failed.
func (s *Store) CompleteApproval(ctx context.Context, approvalID string, state ApprovalState, resultJSON []byte, errMsg string) error {
	nowStr := s.now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
UPDATE approvals
SET state = ?, result_json = ?, error_message = ?, executed_at = ?
WHERE approval_id = ?`,
		string(state), string(resultJSON), errMsg, nowStr, approvalID,
	)
	return err
}

// DenyApproval marks a pending approval as denied by the desktop user.
func (s *Store) DenyApproval(ctx context.Context, approvalID string) error {
	nowStr := s.now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `
UPDATE approvals SET state = 'denied', decided_at = ?
WHERE approval_id = ? AND state = 'pending'`, nowStr, approvalID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return control.NewError(control.CodeRevisionConflict, "approval is not pending", nil)
	}
	_ = s.RecordAudit(ctx, AuditEvent{
		Operation:    "admin.approval.deny",
		Transport:    "desktop",
		ResourceType: "approval",
		ResourceID:   approvalID,
		Decision:     "deny",
		ResultCode:   "denied",
	})
	return nil
}

// RevokePendingApprovals marks pending approvals for principalID (or all if empty) as revoked.
func (s *Store) RevokePendingApprovals(ctx context.Context, principalID string) error {
	if principalID == "" {
		_, err := s.db.ExecContext(ctx, `UPDATE approvals SET state = 'revoked' WHERE state = 'pending'`)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE approvals SET state = 'revoked' WHERE state = 'pending' AND principal_id = ?`, principalID)
	return err
}

// ApproveSecretDestination authorizes sending secretName to allowedOrigin for purpose.
func (s *Store) ApproveSecretDestination(ctx context.Context, secretName, purpose, allowedOrigin, approvedBy string) error {
	secretName = strings.TrimSpace(secretName)
	purpose = strings.TrimSpace(purpose)
	allowedOrigin = strings.ToLower(strings.TrimRight(strings.TrimSpace(allowedOrigin), "/"))
	if secretName == "" || purpose == "" || allowedOrigin == "" {
		return control.NewError(control.CodeValidationFailed, "secret_name, purpose, and allowed_origin are required", nil)
	}
	if approvedBy == "" {
		approvedBy = "desktop"
	}
	_, err := s.db.ExecContext(ctx, `
INSERT OR REPLACE INTO secret_bindings (secret_name, purpose, allowed_origin, approved_by, approved_at)
VALUES (?, ?, ?, ?, ?)`,
		secretName, purpose, allowedOrigin, approvedBy, s.now().UTC().Format(time.RFC3339Nano),
	)
	return err
}

// IsSecretDestinationApproved reports whether secretName is explicitly bound to origin for purpose.
func (s *Store) IsSecretDestinationApproved(ctx context.Context, secretName, purpose, origin string) (bool, error) {
	origin = strings.ToLower(strings.TrimRight(strings.TrimSpace(origin), "/"))
	var n int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(1) FROM secret_bindings
WHERE secret_name = ? AND purpose = ? AND allowed_origin = ?`,
		strings.TrimSpace(secretName), strings.TrimSpace(purpose), origin,
	).Scan(&n)
	return n > 0, err
}

// ListSecretBindings returns all approved destination bindings.
func (s *Store) ListSecretBindings(ctx context.Context) ([]SecretBinding, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT secret_name, purpose, allowed_origin, approved_by, approved_at
FROM secret_bindings ORDER BY approved_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SecretBinding, 0)
	for rows.Next() {
		var b SecretBinding
		var atStr string
		if err := rows.Scan(&b.SecretName, &b.Purpose, &b.AllowedOrigin, &b.ApprovedBy, &atStr); err != nil {
			return nil, err
		}
		b.ApprovedAt, _ = time.Parse(time.RFC3339Nano, atStr)
		out = append(out, b)
	}
	return out, rows.Err()
}
