package controller

import (
	"context"
	"database/sql"
	"time"
)

func migrateDesktop(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
CREATE TABLE cu_operations(
	id TEXT PRIMARY KEY,
	run_id TEXT UNIQUE NOT NULL,
	strategy TEXT NOT NULL,
	scope TEXT NOT NULL,
	target TEXT NOT NULL,
	status TEXT NOT NULL,
	step INTEGER NOT NULL,
	epoch INTEGER NOT NULL,
	created INTEGER NOT NULL,
	updated INTEGER NOT NULL
);
CREATE TABLE cu_effects(
	nonce TEXT PRIMARY KEY,
	operation TEXT NOT NULL REFERENCES cu_operations(id),
	step INTEGER NOT NULL,
	attempt TEXT NOT NULL,
	action TEXT NOT NULL,
	payload_digest TEXT NOT NULL,
	snapshot_digest TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	approval TEXT UNIQUE,
	expires INTEGER NOT NULL,
	consumed INTEGER,
	state TEXT NOT NULL,
	evidence TEXT NOT NULL DEFAULT '',
	created INTEGER NOT NULL,
	updated INTEGER NOT NULL
);
CREATE INDEX cu_unresolved ON cu_effects(state);`)
	return err
}

func (d *Desktop) recordEffect(o *operation, f *effect, state, evidence string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	irreversibleFlag := "local"
	if f.irreversible {
		irreversibleFlag = "irreversible"
	}
	return d.transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO cu_effects(nonce,operation,step,attempt,action,payload_digest,snapshot_digest,fingerprint,approval,expires,consumed,state,evidence,created,updated)
			 VALUES(?,?,?,?,?,?,?,?,?,?,?, ?,?,unixepoch(),unixepoch())`,
			f.nonce, o.id, o.step, o.id, f.action, irreversibleFlag, f.tool, f.target, f.approval, f.expiry, time.Now().UnixMilli(), state, evidence,
		)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE cu_operations SET target=?,step=?,updated=unixepoch() WHERE id=?`, o.target.Identity(), o.step, o.id)
		return err
	})
}

func (d *Desktop) transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *Desktop) recover(ctx context.Context) error {
	return d.transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			UPDATE cu_effects SET state=CASE WHEN state='dispatching' THEN 'outcome_unknown' ELSE 'cancelled_before_dispatch' END, updated=unixepoch()
			WHERE state IN ('dispatching','awaiting_approval');
			UPDATE cu_operations SET status=CASE WHEN id IN (SELECT operation FROM cu_effects WHERE state='outcome_unknown') THEN 'outcome_unknown' ELSE 'interrupted' END, updated=unixepoch()
			WHERE status IN ('running','waiting','dispatching');`)
		return err
	})
}

func (d *Desktop) finish(o *operation, status string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return d.transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE cu_operations SET status=?,step=?,updated=unixepoch() WHERE id=?`, status, o.step, o.id)
		return err
	})
}
