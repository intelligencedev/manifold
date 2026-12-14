package sqlite

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/ncruces/go-sqlite3"
)

// Snapshot copies a consistent, committed view of a local profile, including
// pages still in its write-ahead log. The caller owns the private destination
// directory. Never reuse an existing file or accept a database URI.
func Snapshot(ctx context.Context, source, dest string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !filepath.IsAbs(source) || !filepath.IsAbs(dest) {
		return errors.New("expected absolute database paths")
	}
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("database is unavailable")
	}
	if err := CheckLocalOwners(ctx, source); err != nil {
		return err
	}
	logged, err := usesWriteAheadLog(source)
	if err != nil {
		return err
	}
	alone := logged && !exists(source+"-wal")
	src, err := sqlite3.OpenContext(ctx, readOnlyDSN(source, alone))
	if err != nil {
		return err
	}
	defer src.Close()
	src.SetInterrupt(ctx)
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.Remove(dest)
		}
	}()
	if err := file.Close(); err != nil {
		return err
	}
	if err := copyPages(ctx, src, dest); err != nil {
		return err
	}
	if alone && exists(source+"-wal") {
		return errors.New("database changed during backup")
	}
	if err := CheckLocalOwners(ctx, dest); err != nil {
		return err
	}
	if Inspect(ctx, dest).State != StateOK {
		return errors.New("backup failed integrity check")
	}
	complete = true
	return nil
}

func copyPages(ctx context.Context, src *sqlite3.Conn, dest string) (err error) {
	backup, err := src.BackupInit("main", dest)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, backup.Close()) }()
	for ctx.Err() == nil {
		done, err := backup.Step(256)
		if done || err != nil {
			return err
		}
	}
	return ctx.Err()
}
