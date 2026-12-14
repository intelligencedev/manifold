package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/vec1"
)

// State is the outcome of inspecting a database file.
type State string

const (
	// StateOK means the file is a readable Manifold database and this build
	// can search it.
	StateOK State = "ok"
	// StateMissing means there is no file at the path.
	StateMissing State = "missing"
	// StateLocked means another program kept the file locked.
	StateLocked State = "locked"
	// StateIncompatible means the file is not a Manifold database.
	StateIncompatible State = "incompatible"
	// StateDamaged means SQLite found the file's contents inconsistent.
	StateDamaged State = "damaged"
	// StateTimeout means the inspection ran out of time.
	StateTimeout State = "timeout"
	// StateFailed means the inspection could not finish for another reason.
	StateFailed State = "failed"
)

// inspectBusyTimeout is how long an inspection waits for another program's
// lock before it reports the file as locked.
const inspectBusyTimeout = 2 * time.Second

const fileHeader = "SQLite format 3\x00"

// Inspection describes a database file. It holds nothing from the tables.
type Inspection struct {
	State       State     `json:"state"`
	Detail      string    `json:"detail,omitempty"`
	Path        string    `json:"path"`
	SizeBytes   int64     `json:"sizeBytes"`
	JournalMode string    `json:"journalMode,omitempty"`
	Tables      int       `json:"tables"`
	Migrations  int       `json:"migrations"`
	TextSearch  bool      `json:"textSearch"`
	Vectors     bool      `json:"vectors"`
	StartedAt   time.Time `json:"startedAt"`
	CompletedAt time.Time `json:"completedAt"`
}

// Inspect examines the database file at path without changing it or creating
// a file beside it, and works while Manifold has the same file open. Cancel
// ctx to bound the time it takes.
func Inspect(ctx context.Context, path string) (result Inspection) {
	result = Inspection{State: StateFailed, Path: path, StartedAt: time.Now().UTC()}
	defer func() { result.CompletedAt = time.Now().UTC() }()
	fail := func(state State, format string, args ...any) Inspection {
		result.State, result.Detail = state, fmt.Sprintf(format, args...)
		return result
	}

	if !filepath.IsAbs(path) {
		return fail(StateFailed, "the path must be absolute")
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fail(StateMissing, "there is no file at this path")
	case err != nil:
		return fail(StateFailed, "read the file: %v", err)
	case !info.Mode().IsRegular():
		return fail(StateIncompatible, "this is not a file")
	}
	result.SizeBytes = info.Size()
	logged, err := usesWriteAheadLog(path)
	if err != nil {
		return fail(StateIncompatible, "%v", err)
	}

	// Resolve the same physical path SQLite will use for its log.
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return fail(StateFailed, "cannot resolve the database location")
	}
	wal, statErr := os.Lstat(path + "-wal")
	if (statErr != nil && !errors.Is(statErr, os.ErrNotExist)) || (wal != nil && !wal.Mode().IsRegular()) {
		return fail(StateFailed, "cannot inspect the database log")
	}
	alone := logged && wal == nil
	dsn := readOnlyDSN(path, alone)
	if wal != nil {
		// This diagnostic gets its own in-memory WAL index. A regular
		// mode=ro connection can create or rewrite the user's -shm file.
		name, release := inspectionVFS()
		defer release()
		dsn += "&vfs=" + name + "&_pragma=locking_mode(EXCLUSIVE)&_pragma=temp_store(MEMORY)"
	}
	err = result.read(ctx, dsn, alone)
	if !unchanged(path, info) || !unchanged(path+"-wal", wal) {
		return fail(StateLocked, "database changed during inspection")
	}
	if err != nil {
		return fail(classify(ctx, err), "%v", err)
	}
	result.State = StateOK
	return result
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// usesWriteAheadLog reads the file's header. It rejects files that SQLite
// would refuse or, worse, treat as a new empty database.
func usesWriteAheadLog(path string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("read the file: %w", err)
	}
	defer func() { _ = file.Close() }()
	// Byte 19 is the version needed to read the file: 2 for a write-ahead log.
	header := make([]byte, 20)
	if _, err := io.ReadFull(file, header); err != nil || string(header[:len(fileHeader)]) != fileHeader {
		return false, errors.New("this is not a SQLite database")
	}
	return header[19] == 2, nil
}

// readOnlyDSN opens path for reading. With alone set, SQLite takes no locks
// and opens no other file, which is only right when no log exists.
func readOnlyDSN(path string, alone bool) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), OmitHost: true}
	dsn := fmt.Sprintf("%s?mode=ro&_pragma=busy_timeout(%d)", u.String(), inspectBusyTimeout.Milliseconds())
	if alone {
		dsn += "&immutable=1"
	}
	return dsn
}

func (i *Inspection) read(ctx context.Context, dsn string, alone bool) error {
	db, err := driver.Open(dsn, vec1.Register)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)

	// Read alone, SQLite reports the mode it is using, not the file's.
	if i.JournalMode = "wal"; !alone {
		if i.JournalMode, err = queryJournalMode(ctx, db); err != nil {
			return fmt.Errorf("read the journal mode: %w", err)
		}
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type = 'table'`).Scan(&i.Tables); err != nil {
		return fmt.Errorf("read the table list: %w", err)
	}
	if err := checkResult(ctx, db, "PRAGMA quick_check(1)"); err != nil {
		return fmt.Errorf("check the contents: %w", err)
	}
	err = db.QueryRowContext(ctx, `SELECT count(*) FROM manifold_schema_migrations`).Scan(&i.Migrations)
	if err != nil && strings.Contains(err.Error(), "no such table") {
		return errNotManifold
	} else if err != nil {
		return fmt.Errorf("read the migration record: %w", err)
	}
	if err := probeFTS5(ctx, db); err != nil {
		return err
	}
	i.TextSearch = true
	if _, err := queryVec1Info(ctx, db); err != nil {
		return err
	}
	if err := probeTempVectorQuery(ctx, db); err != nil {
		return err
	}
	i.Vectors = true
	return nil
}

var errNotManifold = errors.New("this SQLite database was not made by Manifold")

var errDamaged = errors.New("SQLite found inconsistent database contents")

// CheckContents verifies the indexes and row constraints of a writable
// recovery copy. SQLite can omit CHECK constraints on read-only connections,
// so Inspect alone cannot establish that a snapshot is safe to restore.
func CheckContents(ctx context.Context, db *sql.DB) error {
	return checkResult(ctx, db, "PRAGMA integrity_check(1)")
}

func checkResult(ctx context.Context, db *sql.DB, query string) error {
	var result string
	if err := db.QueryRowContext(ctx, query).Scan(&result); err != nil {
		return err
	}
	// SQLite diagnostics can contain private table names and values.
	if result != "ok" {
		return errDamaged
	}
	return nil
}

func classify(ctx context.Context, err error) State {
	var code sqlite3.ErrorCode
	switch {
	case ctx.Err() != nil:
		return StateTimeout
	case errors.Is(err, errDamaged):
		return StateDamaged
	case errors.Is(err, errNotManifold):
		return StateIncompatible
	case !errors.As(err, &code):
		return StateFailed
	}
	switch code {
	case sqlite3.BUSY, sqlite3.LOCKED:
		return StateLocked
	case sqlite3.CORRUPT:
		return StateDamaged
	case sqlite3.NOTADB:
		return StateIncompatible
	}
	return StateFailed
}
