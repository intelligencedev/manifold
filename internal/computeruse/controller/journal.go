package controller

import (
	"context"
	"database/sql"
	"errors"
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

// migrateInput adds the kinds of input that arrived while an app was bound or
// that stopped the task.
func migrateInput(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `ALTER TABLE cu_operations ADD COLUMN input TEXT NOT NULL DEFAULT ''`)
	return err
}

// migrateCompare adds how the decision model did next to Vision. The times are
// totals, and the counts of calls turn them into averages.
func migrateCompare(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
ALTER TABLE cu_operations ADD COLUMN actions INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cu_operations ADD COLUMN selector_view TEXT NOT NULL DEFAULT '';
ALTER TABLE cu_operations ADD COLUMN selector_calls INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cu_operations ADD COLUMN selector_answers INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cu_operations ADD COLUMN selector_agreed INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cu_operations ADD COLUMN selector_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cu_operations ADD COLUMN vision_calls INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cu_operations ADD COLUMN vision_ms INTEGER NOT NULL DEFAULT 0;`)
	return err
}

// The states of an action. Every action is dispatching before it is sent, and
// recover turns one that stayed so into effectUnknown.
const (
	effectAwaiting    = "awaiting_approval"
	effectCancelled   = "cancelled_before_dispatch"
	effectDispatching = "dispatching"
	effectDispatched  = "dispatched"
	effectRefused     = "refused"
	effectUnknown     = "outcome_unknown"
)

// openEffect records an action before anything happens in the app.
func (d *Desktop) openEffect(o *operation, f *effect, state string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	irreversibleFlag := "local"
	if f.irreversible {
		irreversibleFlag = "irreversible"
	}
	return d.transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO cu_effects(nonce,operation,step,attempt,action,payload_digest,snapshot_digest,fingerprint,approval,expires,consumed,state,created,updated)
			 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,unixepoch(),unixepoch())`,
			f.nonce, o.id, o.step, o.id, f.action, irreversibleFlag, f.tool, f.target, f.approval, f.expiry, consumedAt(state), state,
		)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE cu_operations SET target=?,step=?,updated=unixepoch() WHERE id=?`, o.target.Identity(), o.step, o.id)
		return err
	})
}

// settleEffect moves a recorded action to its next state.
func (d *Desktop) settleEffect(o *operation, f *effect, state, evidence string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := d.db.ExecContext(ctx,
		`UPDATE cu_effects SET state=?,snapshot_digest=?,evidence=?,consumed=coalesce(consumed,?),updated=unixepoch() WHERE nonce=? AND operation=?`,
		state, f.tool, evidence, consumedAt(state), f.nonce, o.id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(errors.New("desktop action record is missing"), err)
	}
	return nil
}

// consumedAt is when an approval was used, which is when its action is sent.
func consumedAt(state string) any {
	if state == effectDispatching {
		return time.Now().UnixMilli()
	}
	return nil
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
		c := o.compare
		_, err := tx.ExecContext(ctx, `UPDATE cu_operations SET status=?,step=?,input=?,actions=?,
			selector_view=?,selector_calls=?,selector_answers=?,selector_agreed=?,selector_ms=?,vision_calls=?,vision_ms=?,
			updated=unixepoch() WHERE id=?`, status, o.step, o.input, o.sent,
			c.view, o.selectorCalls, c.answers, c.agreed, c.selectorMs, o.plans, c.plannerMs, o.id)
		return err
	})
}
