package databases

import (
	"context"
	"database/sql"
	"fmt"
)

// migrateLegacySQLiteTable renames legacyTable to newTable when legacyTable
// exists and newTable does not, preserving all existing user rows across the
// specialists -> agents rename.
func migrateLegacySQLiteTable(ctx context.Context, db *sql.DB, legacyTable, newTable string) error {
	var legacyExists, newExists int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name=?`, legacyTable).Scan(&legacyExists); err != nil {
		return err
	}
	if legacyExists == 0 {
		return nil
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name=?`, newTable).Scan(&newExists); err != nil {
		return err
	}
	if newExists > 0 {
		return nil
	}
	_, err := db.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE %q RENAME TO %q`, legacyTable, newTable))
	return err
}

// migrateLegacySQLiteColumn renames legacyCol to newCol on table when legacyCol
// exists and newCol does not.
func migrateLegacySQLiteColumn(ctx context.Context, db *sql.DB, table, legacyCol, newCol string) error {
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%q)`, table))
	if err != nil {
		return err
	}
	defer rows.Close()
	hasLegacy := false
	hasNew := false
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return err
		}
		if name == legacyCol {
			hasLegacy = true
		}
		if name == newCol {
			hasNew = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !hasLegacy || hasNew {
		return nil
	}
	_, err = db.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE %q RENAME COLUMN %q TO %q`, table, legacyCol, newCol))
	return err
}
