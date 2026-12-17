package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/vec1"
)

// ErrSharedProfile prevents unfiltered readers and job workers from seeing an
// account's history. Never include an account identifier in this error.
var ErrSharedProfile = errors.New("this database contains records for another account. Manifold left the database unchanged")

// CheckLocalOwners checks an existing desktop database before any writable
// connection or migration. A missing file is a new profile. Historical chat
// used NULL, while the local workspace and durable queues use integer zero.
func CheckLocalOwners(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cfg, err := NormalizeConfig(Config{Path: path})
	if err != nil {
		return err
	}
	if cfg.Path == ":memory:" {
		return nil
	}
	if strings.HasPrefix(cfg.Path, "file:") {
		return errors.New("a desktop database must use a local file path")
	}
	path, err = filepath.Abs(cfg.Path)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("cannot read the desktop database file")
	}
	logged, err := usesWriteAheadLog(path)
	if err != nil {
		return err
	}
	alone := logged && !exists(path+"-wal")
	if logged && !alone && !exists(path+"-shm") {
		return errors.New("cannot safely inspect a detached database log")
	}
	if err := checkFileOwners(ctx, path, alone); err != nil {
		return err
	}
	if alone && exists(path+"-wal") {
		return errors.New("the database changed during the ownership check")
	}
	return nil
}

func checkFileOwners(ctx context.Context, path string, alone bool) error {
	db, err := driver.Open(readOnlyDSN(path, alone), vec1.Register)
	if err != nil {
		return errors.New("cannot open the desktop database for inspection")
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return errors.New("cannot start the database ownership check")
	}
	defer tx.Rollback()
	var marker int
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM manifold_schema_migrations)").Scan(&marker); err != nil {
		return errNotManifold
	}
	return checkOwnershipColumns(ctx, tx)
}

// Inspect physical tables in the same read snapshot. The schema varies by
// release and installed features. Message IDs and worker leases are not owners.
func checkOwnershipColumns(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT t.name,c.name FROM pragma_table_list AS t
 JOIN pragma_table_xinfo(t.name,'main') AS c
 WHERE t.schema='main' AND t.type='table' AND
 (lower(c.name) IN ('user_id','actor_user_id','owner_id','owner_user_id','account_id','tenant_id','tenant')
 OR (lower(t.name)='project_memory_events' AND lower(c.name)='owner')
 OR (lower(t.name)='users' AND lower(c.name)='id'))`)
	if err != nil {
		return errors.New("cannot inspect database ownership columns")
	}
	defer rows.Close()
	type key struct{ table, column string }
	var keys []key
	for rows.Next() {
		var k key
		if err := rows.Scan(&k.table, &k.column); err != nil {
			return errors.New("cannot read database ownership columns")
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return errors.New("incomplete database ownership check")
	}
	quote := func(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
	for _, k := range keys {
		query := "SELECT EXISTS(SELECT 1 FROM main." + quote(k.table)
		col := quote(k.column)
		switch {
		case strings.EqualFold(k.table, "users"):
		case strings.EqualFold(k.column, "tenant"):
			// Graph and vector memory name the owner inside a text namespace:
			// chat:<owner>:... (graphscope.Tenant) and user:<owner> (evolving
			// memory and its snapshot). Other tenants are not accounts.
			query += " WHERE (" + col + " GLOB 'chat:*' AND " + col + " NOT GLOB 'chat:0:*')" +
				" OR (" + col + " GLOB 'user:*' AND " + col + " <> 'user:0' AND " + col + " NOT GLOB 'user:0:*')"
		default:
			query += " WHERE " + col + " IS NOT NULL AND (typeof(" + col + ") <> 'integer' OR " + col + " <> 0)"
		}
		var foreign bool
		if err := tx.QueryRowContext(ctx, query+")").Scan(&foreign); err != nil {
			return errors.New("cannot verify database ownership")
		}
		if foreign {
			return ErrSharedProfile
		}
	}
	return nil
}
