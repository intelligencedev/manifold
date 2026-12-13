package browser

import (
	"context"
	"database/sql"
	"errors"
)

// Per-owner choices can narrow the host policy but never add an origin,
// executable, profile or action to it.
type Preferences struct {
	Revision int64 `json:"revision"`
	Paused   bool  `json:"paused"`
	TextOnly bool  `json:"textOnly"`
	NoEdits  bool  `json:"noEdits"`
}

func (a *Chat) Preferences(ctx context.Context, user int64) (Preferences, error) {
	var p Preferences
	if user < 0 {
		return p, Denied
	}
	err := a.svc.db.QueryRowContext(ctx, `SELECT revision,paused,text_only,no_edits FROM browser_preferences WHERE user_id=?`, user).Scan(&p.Revision, &p.Paused, &p.TextOnly, &p.NoEdits)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	return p, err
}
func (a *Chat) Update(ctx context.Context, user int64, p Preferences) error {
	if user < 0 || p.Revision < 0 {
		return Denied
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return Stale
	}
	var result sql.Result
	var err error
	if p.Revision == 0 {
		result, err = a.svc.db.ExecContext(ctx, "INSERT OR IGNORE INTO browser_preferences VALUES(?,1,?,?,?)", user, p.Paused, p.TextOnly, p.NoEdits)
	} else {
		result, err = a.svc.db.ExecContext(ctx, `UPDATE browser_preferences SET revision=revision+1,paused=?,text_only=?,no_edits=? WHERE user_id=? AND revision=?`, p.Paused, p.TextOnly, p.NoEdits, user, p.Revision)
	}
	if err != nil {
		a.mu.Unlock()
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		a.mu.Unlock()
		return Stale
	}
	a.stopOwnerLocked(user)
	a.mu.Unlock()
	return nil
}

// StopOwner invalidates grants when a shared preference changes.
func (a *Chat) StopOwner(user int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopOwnerLocked(user)
}
func (a *Chat) stopOwnerLocked(user int64) {
	// Stop pre-change leases even when the change broadens the user's preference.
	for k, perm := range a.active {
		if k.user == user {
			a.stopLocked(k, perm)
		}
	}
}
