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
	return readPreferences(ctx, a.svc.db, user)
}

// Preferences works before pairing. Opening Settings must not create a
// browser session, a listener or a grant.
func (c *Chrome) Preferences(ctx context.Context, user int64) (Preferences, error) {
	if err := c.ensurePreferences(ctx); err != nil {
		return Preferences{}, err
	}
	return readPreferences(ctx, c.db, user)
}

func (c *Chrome) ensurePreferences(ctx context.Context) error {
	if c.db == nil {
		return Denied
	}
	_, err := c.db.ExecContext(ctx, preferencesSchema)
	return err
}

func readPreferences(ctx context.Context, db *sql.DB, user int64) (Preferences, error) {
	var p Preferences
	if user < 0 {
		return p, Denied
	}
	err := db.QueryRowContext(ctx, `SELECT revision,paused,text_only,no_edits FROM browser_preferences WHERE user_id=?`, user).Scan(&p.Revision, &p.Paused, &p.TextOnly, &p.NoEdits)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	return p, err
}
func (a *Chat) Update(ctx context.Context, user int64, p Preferences) error {
	a.mu.Lock()
	var stopped int
	defer func() { a.mu.Unlock(); a.recordStops(stopped) }()
	if a.closed {
		return Stale
	}
	if err := writePreferences(ctx, a.svc.db, user, p); err != nil {
		return err
	}
	stopped = a.stopOwnerLocked(user)
	return nil
}

// Update saves a restriction even when no extension is connected. Resolve the
// current chat after committing so a concurrent pairing cannot miss revocation.
func (c *Chrome) Update(ctx context.Context, user int64, p Preferences) error {
	if err := c.ensurePreferences(ctx); err != nil {
		return err
	}
	if err := writePreferences(ctx, c.db, user, p); err != nil {
		return err
	}
	if chat := c.Chat(); chat != nil {
		chat.StopOwner(user)
	}
	return nil
}

func writePreferences(ctx context.Context, db *sql.DB, user int64, p Preferences) error {
	if user < 0 || p.Revision < 0 {
		return Denied
	}
	var result sql.Result
	var err error
	if p.Revision == 0 {
		result, err = db.ExecContext(ctx, "INSERT OR IGNORE INTO browser_preferences VALUES(?,1,?,?,?)", user, p.Paused, p.TextOnly, p.NoEdits)
	} else {
		result, err = db.ExecContext(ctx, `UPDATE browser_preferences SET revision=revision+1,paused=?,text_only=?,no_edits=? WHERE user_id=? AND revision=?`, p.Paused, p.TextOnly, p.NoEdits, user, p.Revision)
	}
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return Stale
	}
	return nil
}

// StopOwner invalidates grants when a shared preference changes.
func (a *Chat) StopOwner(user int64) {
	a.mu.Lock()
	stopped := a.stopOwnerLocked(user)
	a.mu.Unlock()
	a.recordStops(stopped)
}
func (a *Chat) stopOwnerLocked(user int64) int {
	stopped := 0
	// Stop pre-change leases even when the change broadens the user's preference.
	for k, perm := range a.active {
		if k.user == user {
			a.stopLocked(k, perm)
			stopped++
		}
	}
	return stopped
}
