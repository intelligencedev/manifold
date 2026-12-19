package browser

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"manifold/internal/signals"
)

const preferencesSchema = `
CREATE TABLE IF NOT EXISTS browser_preferences(
 user_id INTEGER PRIMARY KEY, revision INTEGER NOT NULL, paused INTEGER NOT NULL, text_only INTEGER NOT NULL, no_edits INTEGER NOT NULL);
`

const schema = preferencesSchema + `
CREATE TABLE IF NOT EXISTS browser_bindings(
 id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, chat TEXT NOT NULL, scope_hash TEXT NOT NULL, expires INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS browser_chat ON browser_bindings(user_id,chat);
CREATE TABLE IF NOT EXISTS browser_grants(
 binding TEXT NOT NULL,digest TEXT NOT NULL,expires INTEGER NOT NULL,PRIMARY KEY(binding,digest));
CREATE TABLE IF NOT EXISTS browser_operations(
 id TEXT PRIMARY KEY,binding TEXT NOT NULL,scope_hash TEXT NOT NULL,call_key TEXT NOT NULL,effect TEXT NOT NULL,
 phase TEXT NOT NULL,created INTEGER NOT NULL,UNIQUE(scope_hash,call_key));
CREATE UNIQUE INDEX IF NOT EXISTS browser_effect ON browser_operations(scope_hash,effect) WHERE effect!='';
CREATE TABLE IF NOT EXISTS browser_evidence(
 id TEXT PRIMARY KEY,binding TEXT NOT NULL,expires INTEGER NOT NULL,data BLOB NOT NULL);
CREATE INDEX IF NOT EXISTS browser_evidence_owner ON browser_evidence(binding);`

type lease struct {
	binding  Binding
	canceled context.Context
	cancel   context.CancelFunc
	queue    chan struct{}
	waiting  chan struct{}
	expires  int64
	redact   *strings.Replacer
}
type Service struct {
	recorder signals.Recorder
	db       *sql.DB
	driver   Driver
	key      cipher.AEAD
	mu       sync.Mutex
	leases   map[string]*lease
	now      func() time.Time
}

func New(ctx context.Context, db *sql.DB, driver Driver, key []byte) (*Service, error) {
	if db == nil || driver == nil || len(key) != 32 {
		return nil, Invalid
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	if _, err = db.ExecContext(ctx, schema); err != nil {
		return nil, err
	}
	return &Service{recorder: signals.RecorderFrom(ctx), db: db, driver: driver, key: aead, leases: make(map[string]*lease), now: time.Now}, nil
}

// Bind is called by trusted host code only. The tool contract cannot create
// leases, widen a delegation, set an owner, or mint an approval.
func (s *Service) Bind(ctx context.Context, scope Scope, site string, write bool, secrets ...string) (Binding, error) {
	if scope.User < 0 || scope.Chat == "" || scope.Project == "" || scope.Run == "" || scope.Agent == "" || origin(site) == "" || origin(site) != site {
		return Binding{}, Denied
	}
	b := Binding{scope, rand.Text(), site, write}
	pairs := []string{}
	for _, v := range secrets {
		if v != "" {
			pairs = append(pairs, v, "[redacted]")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, "INSERT INTO browser_bindings VALUES(?,?,?,?,?)", b.ID, b.User, b.Chat, digest(b), s.now().Add(time.Hour).Unix())
	if err != nil {
		return Binding{}, err
	}
	life, cancel := context.WithTimeout(context.Background(), time.Hour)
	s.leases[b.ID] = &lease{binding: b, canceled: life, cancel: cancel, queue: make(chan struct{}, 1), waiting: make(chan struct{}, 16), expires: s.now().Add(time.Hour).Unix(), redact: strings.NewReplacer(pairs...)}
	return b, nil
}
func (s *Service) get(b Binding) (*lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.leases[b.ID]
	if l == nil || l.binding != b || l.canceled.Err() != nil || l.expires <= s.now().Unix() {
		return nil, Stale
	}
	return l, nil
}
func (s *Service) Approve(ctx context.Context, b Binding, c Command, displayed string) error {
	if _, err := s.get(b); err != nil {
		return err
	}
	if !b.Write || !c.write() || !c.valid() || b.Digest(c) != displayed {
		return Denied
	}
	result, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO browser_grants SELECT id,?,? FROM browser_bindings WHERE id=? AND scope_hash=? AND expires>?`, displayed, s.now().Add(2*time.Minute).Unix(), b.ID, digest(b), s.now().Unix())
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return Stale
	}
	return nil
}
func (s *Service) Revoke(ctx context.Context, user int64, chat string) error {
	if user < 0 || chat == "" {
		return Denied
	}
	s.mu.Lock()
	var ids []string
	for id, l := range s.leases {
		if l.binding.User == user && l.binding.Chat == chat {
			l.cancel()
			delete(s.leases, id)
			ids = append(ids, id)
		}
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e == nil {
		defer tx.Rollback()
		// Multiple drivers share SQLite. Revoke only this service's bindings.
		for _, id := range ids {
			for _, q := range []string{
				"DELETE FROM browser_evidence WHERE binding=?",
				"DELETE FROM browser_grants WHERE binding=?",
				"DELETE FROM browser_bindings WHERE id=?",
			} {
				if _, e = tx.ExecContext(ctx, q, id); e != nil {
					break
				}
			}
			if e != nil {
				break
			}
		}
		if e == nil {
			e = tx.Commit()
		} else {
			tx.Rollback()
		}
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.driver.Release(id)
	}
	return e
}
func (s *Service) Evidence(ctx context.Context, b Binding, id string) ([]byte, error) {
	if _, e := s.get(b); e != nil {
		return nil, e
	}
	var data []byte
	now := s.now().Unix()
	e := s.db.QueryRowContext(ctx, `SELECT e.data FROM browser_evidence e JOIN browser_bindings b ON e.binding=b.id WHERE e.id=? AND b.id=? AND b.scope_hash=? AND b.expires>? AND e.expires>?`, id, b.ID, digest(b), now, now).Scan(&data)
	if e != nil {
		return nil, Denied
	}
	return s.key.Open(nil, nil, data, []byte(b.ID+":"+id))
}
func (s *Service) store(ctx context.Context, b Binding, data []byte) (string, error) {
	if len(data) > 12<<20 {
		return "", Invalid
	}
	id := rand.Text()
	sealed := s.key.Seal(nil, nil, data, []byte(b.ID+":"+id))
	r, e := s.db.ExecContext(ctx, `INSERT INTO browser_evidence SELECT ?,id,?,? FROM browser_bindings WHERE id=? AND scope_hash=? AND expires>?`, id, s.now().Add(24*time.Hour).Unix(), sealed, b.ID, digest(b), s.now().Unix())
	if e != nil {
		return "", e
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return "", Stale
	}
	return id, nil
}
func (s *Service) Run(ctx context.Context, b Binding, call string, c Command) (result Observation, runErr error) {
	op := execution{driver: s.driverKind(), action: actionKind(c)}
	defer op.finish(ctx, &result, &runErr)
	var empty Observation
	if call == "" || !c.valid() {
		return empty, Invalid
	}
	if b.Origin == ChromeWide {
		if l, ok := s.driver.(*chromeLink); !ok || l.site != ChromeWide || c.write() {
			return empty, Denied
		}
		if c.URL != "" && !chromeSiteAllowed(b.Origin, origin(c.URL)) {
			if chromeLocalSite(origin(c.URL)) {
				return empty, chromeLocalNotShared
			}
			return empty, Denied
		}
	} else if c.URL != "" && origin(c.URL) != b.Origin {
		// The user chose this site, so naming it tells the model nothing new
		// and stops it guessing other addresses.
		if _, ok := s.driver.(*chromeLink); ok {
			return empty, chromeFailure("chrome_outside_site: this chat shares only " + b.Origin + ". Open URLs on that exact origin, or tell the user which other site to connect")
		}
		return empty, Denied
	} else if c.write() && !b.Write {
		return empty, Denied
	}
	l, e := s.get(b)
	if e != nil {
		return empty, e
	}
	select {
	case l.waiting <- struct{}{}:
		defer func() { <-l.waiting }()
	default:
		return empty, Unavailable
	}
	// Queued calls retain their caller deadline, but get an independent
	// execution budget once earlier operations release the binding.
	queueTimer := time.NewTimer(30 * time.Second)
	defer queueTimer.Stop()
	select {
	case <-ctx.Done():
		return empty, ctx.Err()
	case <-l.canceled.Done():
		return empty, Stale
	case <-queueTimer.C:
		return empty, context.DeadlineExceeded
	case l.queue <- struct{}{}:
	}
	defer func() { <-l.queue }()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stop := context.AfterFunc(l.canceled, cancel)
	defer stop()
	if _, e = s.get(b); e != nil {
		return empty, e
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if !c.write() {
		var ok int
		if e = s.db.QueryRowContext(ctx, "SELECT 1 FROM browser_bindings WHERE id=? AND expires>?", b.ID, s.now().Unix()).Scan(&ok); e != nil {
			if l.canceled.Err() == nil && ctx.Err() != nil {
				return empty, ctx.Err()
			}
			return empty, Stale
		}
		op.started = time.Now()
		out, err := s.driver.Execute(ctx, b, c, rand.Text())
		if l.canceled.Err() != nil {
			return empty, Stale
		}
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		if _, ok := err.(chromeFailure); ok {
			return empty, err
		}
		if err == Stale || err == Denied || err == Invalid {
			return empty, err
		}
		if err != nil {
			return empty, Unavailable
		}
		obs := Observation{Progress: out.Progress, Origin: out.Origin, Tab: c.Tab, Document: out.Document, Partial: out.Partial, WaitMatched: out.WaitMatched}
		if len(obs.Document) > 128 || strings.ContainsAny(obs.Document, " /?:") {
			return empty, Invalid
		}
		text := l.redact.Replace(out.Text)
		if len(text) > 8192 {
			text = strings.ToValidUTF8(text[:8192], "")
			obs.Partial = true
		}
		obs.Text = text
		if len(out.PNG) > 0 && c.Action == "capture" {
			obs.Evidence, e = s.store(ctx, b, out.PNG)
			if e != nil {
				return empty, e
			}
		}
		return obs, nil
	}
	return s.write(ctx, b, call, c, &op)
}

// A dispatch marker commits before the remote effect. On any later retry
// verify the original operation, even if the model changed its call ID.
func (s *Service) write(ctx context.Context, b Binding, call string, c Command, op *execution) (Observation, error) {
	var empty Observation
	key := digest(b.Scope)
	semantic := c
	semantic.Document = ""
	effect := digest([]any{b.Origin, semantic})
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return empty, e
	}
	defer tx.Rollback()
	now := s.now().Unix()
	var id, phase, old string
	e = tx.QueryRowContext(ctx, `SELECT id,phase,effect FROM browser_operations WHERE scope_hash=? AND (call_key=? OR effect=?) ORDER BY call_key=? DESC LIMIT 1`, key, digest(call), effect, digest(call)).Scan(&id, &phase, &old)
	if e == nil {
		tx.Rollback()
		if old != effect {
			return empty, Denied
		}
		if phase == "verified" {
			return Observation{Verified: true}, nil
		}
	} else if errors.Is(e, sql.ErrNoRows) {
		r, err := tx.ExecContext(ctx, `DELETE FROM browser_grants WHERE binding=? AND digest=? AND expires>? AND EXISTS(SELECT 1 FROM browser_bindings WHERE id=? AND expires>?)`, b.ID, b.Digest(c), now, b.ID, now)
		if err != nil {
			return empty, err
		}
		if n, _ := r.RowsAffected(); n != 1 {
			return empty, Denied
		}
		id = rand.Text()
		_, e = tx.ExecContext(ctx, `INSERT INTO browser_operations VALUES(?,?,?,?,?,'dispatching',?)`, id, b.ID, key, digest(call), effect, now)
		if e != nil {
			return empty, e
		}
		if e = tx.Commit(); e != nil {
			return empty, e
		}
		if _, e = s.get(b); e != nil || ctx.Err() != nil {
			return empty, Unknown
		}
		op.started = time.Now()
		_, _ = s.driver.Execute(ctx, b, c, id)
	} else {
		return empty, e
	}
	if _, e = s.get(b); e != nil || ctx.Err() != nil {
		return empty, Unknown
	}
	verified, err := s.driver.Verify(ctx, b, id)
	if err != nil || !verified || ctx.Err() != nil {
		return empty, Unknown
	}
	if _, e = s.get(b); e != nil {
		return empty, Unknown
	}
	if _, e = s.db.ExecContext(ctx, "UPDATE browser_operations SET phase='verified' WHERE id=?", id); e != nil {
		return empty, Unknown
	}
	return Observation{Verified: true}, nil
}
func (s *Service) Prune(ctx context.Context) error {
	now := s.now().Unix()
	s.mu.Lock()
	var release []string
	for id, l := range s.leases {
		if l.expires <= now || l.canceled.Err() != nil {
			l.cancel()
			release = append(release, id)
			delete(s.leases, id)
		}
	}
	s.mu.Unlock()
	for _, id := range release {
		s.driver.Release(id)
	}
	for _, table := range []string{"browser_evidence", "browser_grants"} {
		if _, err := s.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE NOT EXISTS(SELECT 1 FROM browser_bindings WHERE id="+table+".binding AND expires>?)", now); err != nil {
			return err
		}
	}
	for _, table := range []string{"browser_evidence", "browser_grants", "browser_bindings"} {
		if _, e := s.db.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE expires<=?", table), now); e != nil {
			return e
		}
	}
	_, e := s.db.ExecContext(ctx, "DELETE FROM browser_operations WHERE phase='verified' AND created<?", s.now().Add(-30*24*time.Hour).Unix())
	return e
}
