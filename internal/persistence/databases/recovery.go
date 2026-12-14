package databases

import (
	"context"
	"database/sql"
	"errors"
	"os"

	"manifold/internal/persistence/sqlite"
	"manifold/internal/secrets"
)

// ErrUnfinishedTasks prevents replaying an external action from an old lease.
var ErrUnfinishedTasks = errors.New("finish or cancel outstanding tasks before backing up")

// RecoverySummary contains only local counts, never secret or artifact values.
type RecoverySummary struct {
	Secrets   int   `json:"secrets"`
	Artifacts int   `json:"artifacts"`
	Paused    int64 `json:"paused"`
}

// PrepareRecovery checks a private, disposable snapshot. Opening the current
// stores may migrate their tables, so never pass a live file or the original
// backup. Schedule changes are confined to the disposable copy.
func PrepareRecovery(ctx context.Context, path string, codec secrets.Codec) (summary RecoverySummary, err error) {
	if info, e := os.Lstat(path); e != nil || !info.Mode().IsRegular() || codec == nil {
		return summary, errors.New("invalid recovery copy")
	}
	if err = sqlite.CheckLocalOwners(ctx, path); err != nil {
		return summary, err
	}
	db, err := sqlite.Open(ctx, sqlite.Config{Path: path})
	if err != nil {
		return summary, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if err = sqlite.CheckContents(ctx, db); err != nil {
		return summary, err
	}
	if err = checkReferences(ctx, db, codec, &summary); err != nil {
		return summary, errors.New("cannot verify encrypted records or linked artifacts")
	}
	var tasks, rooms bool
	if err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='durable_tasks'),EXISTS(SELECT 1 FROM sqlite_schema WHERE name='pulse_rooms')").Scan(&tasks, &rooms); err != nil {
		return summary, err
	}
	if tasks {
		var active bool
		if err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM durable_tasks WHERE status IS NULL OR status NOT IN ('completed','failed','cancelled'))").Scan(&active); err != nil {
			return summary, err
		}
		if active {
			return summary, ErrUnfinishedTasks
		}
	}
	if rooms {
		result, e := db.ExecContext(ctx, "UPDATE pulse_rooms SET enabled=0 WHERE enabled<>0")
		if e != nil {
			return summary, e
		}
		summary.Paused, err = result.RowsAffected()
		if err != nil {
			return summary, err
		}
	}
	return summary, stripLiveAccess(ctx, db)
}

func checkReferences(ctx context.Context, db *sql.DB, key secrets.Codec, summary *RecoverySummary) error {
	named := NewSQLiteNamedSecretsStoreWithCodec(db, key)
	entries, err := named.List(ctx, 0)
	if err != nil {
		return err
	}
	names := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if _, ok, err := named.GetValue(ctx, 0, entry.Name); err != nil || !ok {
			return errors.New("unreadable secret")
		}
		names[entry.Name] = true
	}
	summary.Secrets = len(names)
	specialists, err := NewSQLiteSpecialistsStoreWithCodec(db, key).List(ctx, 0)
	if err != nil {
		return err
	}
	for _, sp := range specialists {
		if sp.APIKeySecret != "" && !names[sp.APIKeySecret] {
			return errors.New("missing credential reference")
		}
	}
	if _, err := NewSQLiteMCPStoreWithCodec(db, key).List(ctx, 0); err != nil {
		return err
	}
	if err := NewSQLiteArtifactStore(db).Init(ctx); err != nil {
		return err
	}
	var broken int
	err = db.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE
 json_extract(payload,'$.id') IS NOT id OR
 json_extract(payload,'$.contentHash') IS NOT content_hash OR
 coalesce(json_extract(payload,'$.tenantId'),0) IS NOT tenant_id)
 FROM artifact_records`).Scan(&summary.Artifacts, &broken)
	if err != nil || broken != 0 {
		return errors.New("invalid artifact")
	}
	return nil
}

// The source keeps its grants. A restored database must explicitly reconnect
// and regain consent. Keep operation receipts to prevent duplicate effects.
func stripLiveAccess(ctx context.Context, db *sql.DB) error {
	for _, table := range []string{"browser_evidence", "browser_grants", "browser_bindings", "browser_connections", "command_policy_session_overrides", "sessions"} {
		var exists bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type='table' AND name=? COLLATE NOCASE)", table).Scan(&exists); err != nil {
			return err
		}
		if exists {
			if _, err := db.ExecContext(ctx, "DELETE FROM "+table); err != nil {
				return err
			}
		}
	}
	// Repack the copy so that discarded records and free pages cannot be
	// recovered from an exported file. No other connection owns this copy.
	_, err := db.ExecContext(ctx, "VACUUM")
	return err
}
