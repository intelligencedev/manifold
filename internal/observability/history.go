package observability

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/ncruces/go-sqlite3/driver"

	"manifold/internal/signals"
)

const (
	historyID    = 0x4d464447
	historyBytes = 60 << 20 // reserve a second copy for the rollback journal
)

type history struct {
	db      *sql.DB
	path    string
	cleaned time.Time
	sampled time.Time
	evicted bool
	days    int
	paused  bool
}

func openHistory(ctx context.Context, home string) (*history, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(home) {
		return nil, os.ErrInvalid
	}
	dir := filepath.Join(home, "diagnostics")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return nil, os.ErrInvalid
	}
	path := filepath.Join(dir, "events.sqlite")
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), OmitHost: true}
	db, err := driver.Open(u.String() + "?_pragma=busy_timeout(100)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	h := &history{db: db, path: path}
	if err = h.initialize(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return h, nil
}

func (h *history) initialize(ctx context.Context) error {
	var id, version, tables, pageSize int
	for _, q := range []struct {
		sql   string
		value *int
	}{
		{"PRAGMA application_id", &id}, {"PRAGMA user_version", &version},
		{"SELECT count(*) FROM sqlite_master", &tables}, {"PRAGMA page_size", &pageSize},
	} {
		if err := h.db.QueryRowContext(ctx, q.sql).Scan(q.value); err != nil {
			return err
		}
	}
	if !(id == historyID && (version >= 1 && version <= 5) || id == 0 && version == 0 && tables == 0) {
		return errors.New("unsupported diagnostics database")
	}
	for _, q := range []string{"PRAGMA journal_mode=DELETE", "PRAGMA secure_delete=ON", "PRAGMA max_page_count=" + strconv.Itoa(historyBytes/pageSize)} {
		if _, err := h.db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	if version == 5 {
		return h.loadRetention(ctx)
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ddl := []string{
		"PRAGMA application_id=" + strconv.Itoa(historyID),
		"CREATE TABLE receipt (key TEXT PRIMARY KEY, at INTEGER NOT NULL) WITHOUT ROWID",
		"CREATE INDEX receipt_age ON receipt(at)",
		"CREATE TABLE detail (id TEXT PRIMARY KEY, at INTEGER NOT NULL, run TEXT NOT NULL, line BLOB NOT NULL) WITHOUT ROWID",
		"CREATE INDEX detail_time ON detail(at,id)",
		"CREATE INDEX detail_run ON detail(run,at,id)",
		"CREATE TABLE span (id TEXT PRIMARY KEY, at INTEGER NOT NULL, trace TEXT, span TEXT, parent TEXT) WITHOUT ROWID",
		"CREATE INDEX span_age ON span(at)",
		"CREATE INDEX span_trace ON span(trace,at,id)",
		"CREATE TABLE bucket (at INTEGER, resolution INTEGER, event TEXT, outcome TEXT, family TEXT, usage TEXT, band INTEGER, n INTEGER, input INTEGER, output INTEGER, cached INTEGER, reasoning INTEGER, PRIMARY KEY(at,resolution,event,outcome,family,usage,band)) WITHOUT ROWID",
	}
	if version > 0 {
		ddl = nil
	}
	if version == 1 {
		ddl = append(ddl, "ALTER TABLE bucket RENAME COLUMN provider TO family")
	}
	if version < 2 {
		ddl = append(ddl, "CREATE INDEX detail_kind ON detail(json_extract(CAST(line AS TEXT),'$.event'),at,id)")
	}
	if version < 3 {
		ddl = append(ddl, "CREATE TABLE retention (id INTEGER PRIMARY KEY CHECK(id=1),days INTEGER NOT NULL CHECK(days IN (1,7,30)), paused INTEGER NOT NULL CHECK(paused IN (0,1)))", "INSERT INTO retention VALUES(1,30,0)")
	}
	// A receipt proves an event happened, not that the writer ran in the
	// intervening minutes. Start coverage at upgrade without backfilling.
	if version < 4 {
		ddl = append(ddl, "CREATE TABLE coverage (at INTEGER PRIMARY KEY CHECK(at%60=0))")
	}
	ddl = append(ddl, "CREATE TABLE estimate (at INTEGER, currency TEXT, amount REAL NOT NULL, n INTEGER NOT NULL, PRIMARY KEY(at,currency)) WITHOUT ROWID", "PRAGMA user_version=5")
	for _, q := range ddl {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return h.loadRetention(ctx)
}

// Only lifecycle facts with a stable identity deduplicate across delivery.
// A repeated verification or state change is a separate observation.
func factKey(r logRecord) string {
	switch r.Event {
	case signals.NameRunStarted, signals.NameRunEnded, signals.NameRunFirstVisible:
		return string(r.Event) + "/" + r.Run
	case signals.NameAttemptStarted, signals.NameAttemptFirstContent, signals.NameAttemptEnded:
		return string(r.Event) + "/" + r.Call + "/" + strconv.Itoa(r.Try)
	default:
		return r.EventID
	}
}

const mergeBucket = " ON CONFLICT DO UPDATE SET n=n+excluded.n,input=input+excluded.input,output=output+excluded.output,cached=cached+excluded.cached,reasoning=reasoning+excluded.reasoning"

func (h *history) write(ctx context.Context, now time.Time, batch []logRecord) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cleanup := h.cleaned.IsZero() || now.Before(h.cleaned) || now.Sub(h.cleaned) >= time.Minute
	if cleanup {
		if err := expire(ctx, tx, now, h.days); err != nil {
			return err
		}
	}
	pressure, err := relievePressure(ctx, tx, historyBytes*9/10, len(batch))
	if err != nil {
		return err
	}
	minute := now.Truncate(time.Minute)
	if !minute.Equal(h.sampled) {
		if _, err := tx.ExecContext(ctx, "INSERT INTO coverage(at) VALUES(?) ON CONFLICT DO NOTHING", minute.Unix()); err != nil {
			return err
		}
	}
	for _, r := range batch {
		if err := storeRecord(ctx, tx, now, r, h.days, h.paused); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	h.sampled = minute
	h.evicted = pressure
	if cleanup {
		h.cleaned = now
	}
	return nil
}

func storeRecord(ctx context.Context, tx *sql.Tx, now time.Time, r logRecord, days int, paused bool) error {
	if r.Time.Before(now.Add(-time.Duration(days) * 24 * time.Hour)) {
		return nil
	}
	at := r.Time.UnixMicro()
	res, err := tx.ExecContext(ctx, "INSERT INTO receipt(key,at) VALUES(?,?) ON CONFLICT DO NOTHING", factKey(r), at)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if !paused && r.Trace != "" && !r.Time.Before(now.Add(-72*time.Hour)) {
		if _, err := tx.ExecContext(ctx, "INSERT INTO span VALUES(?,?,?,?,?)", r.EventID, at, r.Trace, r.Span, r.Parent); err != nil {
			return err
		}
	}
	r.Trace, r.Span, r.Parent = "", "", ""
	if !paused && !r.Time.Before(now.Add(-7*24*time.Hour)) {
		if _, err := tx.ExecContext(ctx, "INSERT INTO detail VALUES(?,?,?,?)", r.EventID, at, r.Run, r.line()); err != nil {
			return err
		}
	}
	resolution := time.Minute
	if r.Time.Before(now.Add(-48 * time.Hour).Truncate(time.Hour)) {
		resolution = time.Hour
	}
	if r.charge.currency != "" {
		_, err = tx.ExecContext(ctx, "INSERT INTO estimate VALUES(?,?,?,1) ON CONFLICT(at,currency) DO UPDATE SET n=n+1, amount=amount+excluded.amount", r.Time.Truncate(resolution).Unix(), r.charge.currency, r.charge.amount)
		if err != nil {
			return err
		}
	}
	band := -1
	if r.Duration != nil {
		band = 0
		for _, limit := range signals.DurationBuckets() {
			if *r.Duration <= limit*1000 {
				break
			}
			band++
		}
	}
	family := string(r.Provider)
	if r.Event == signals.NameBrowserEnded {
		// Encode only bounded enum values. Existing minute and hour compaction
		// group on family, keeping partial and stale subsets independently additive.
		family = string(r.Driver) + "/" + string(r.Action)
		if r.Partial {
			family += "/partial"
		} else if r.Stale {
			family += "/stale"
		}
	}
	if r.Event == signals.NameToolEnded {
		family = string(r.Tool)
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO bucket VALUES(?,?,?,?,?,?,?,1,?,?,?,?)"+mergeBucket, r.Time.Truncate(resolution).Unix(), int(resolution/time.Second), r.Event, r.Outcome, family, r.Usage, band, r.Input, r.Output, r.Cached, r.Reasoning)
	return err
}

func expire(ctx context.Context, tx *sql.Tx, now time.Time, days int) error {
	cutoff := now.Add(-48 * time.Hour).Truncate(time.Hour).Unix()
	oldest := now.Add(-time.Duration(days) * 24 * time.Hour)
	for _, q := range []struct {
		sql    string
		cutoff int64
	}{
		{"DELETE FROM coverage WHERE at<?", oldest.Truncate(time.Minute).Unix()},
		{"DELETE FROM coverage WHERE at>?", now.Unix()},
		{"DELETE FROM receipt WHERE at<?", oldest.UnixMicro()},
		{"DELETE FROM span WHERE at<?", now.Add(-time.Duration(min(3, days)) * 24 * time.Hour).UnixMicro()},
		{"DELETE FROM detail WHERE at<?", now.Add(-time.Duration(min(7, days)) * 24 * time.Hour).UnixMicro()},
		{"DELETE FROM estimate WHERE at<?", oldest.Truncate(time.Hour).Unix()},
		{"DELETE FROM bucket WHERE at<?", oldest.Truncate(time.Hour).Unix()},
		{"INSERT INTO bucket SELECT (at/3600)*3600,3600,event,outcome,family,usage,band,sum(n),sum(input),sum(output),sum(cached),sum(reasoning) FROM bucket WHERE resolution=60 AND at<? GROUP BY (at/3600),event,outcome,family,usage,band" + mergeBucket, cutoff},
		{"DELETE FROM bucket WHERE resolution=60 AND at<?", cutoff},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.cutoff); err != nil {
			return err
		}
	}
	return nil
}

// Reclaim old detail before compact counters. Retain receipts as long as
// possible to prevent duplicate accounting after a restart.
func relievePressure(ctx context.Context, tx *sql.Tx, limit int64, incoming int) (bool, error) {
	var used int64
	if err := tx.QueryRowContext(ctx, "SELECT (page_count-freelist_count)*page_size FROM pragma_page_count,pragma_freelist_count,pragma_page_size").Scan(&used); err != nil {
		return false, err
	}
	if used < limit {
		return false, nil
	}
	// A busy writer can replace every span just removed. If a tier is
	// smaller than the arriving batch, move to the next one while there
	// is still space for a new transaction. Each delete is bounded.
	evicted := false
	for _, q := range []string{
		"DELETE FROM span WHERE id IN (SELECT id FROM span ORDER BY at LIMIT 512)",
		"DELETE FROM detail WHERE id IN (SELECT id FROM detail ORDER BY at LIMIT 512)",
		"DELETE FROM receipt WHERE key IN (SELECT key FROM receipt ORDER BY at LIMIT 512)",
		"DELETE FROM estimate WHERE at<coalesce((SELECT min(at) FROM bucket),9223372036854775807)",
		"DELETE FROM bucket WHERE at=(SELECT min(at) FROM bucket)",
	} {
		result, err := tx.ExecContext(ctx, q)
		if err != nil {
			return false, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return false, err
		}
		evicted = evicted || count > 0
		if count > int64(incoming) {
			break
		}
	}
	return evicted, nil
}
