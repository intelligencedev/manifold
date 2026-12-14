package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"manifold/internal/config"
	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/profile"
	"manifold/internal/secrets"
)

// Backups accepts no paths from the webview. It also runs in recovery,
// before there is a backend or any provider credential.
type Backups struct {
	mu                   sync.Mutex
	save, choose, folder func() (string, error)
	ask                  func(context.Context, string) bool
}

var (
	errBackup   = errors.New("cannot save a verified backup. Check the original key, file access and free space")
	errLocation = errors.New("cannot switch storage locations")
)

// NewBackups uses native dialogs for file access and final confirmation.
func NewBackups(app *application.App) *Backups {
	return &Backups{
		save: func() (string, error) {
			dialog := app.Dialog.SaveFile().SetMessage("Back up this database").SetFilename("Manifold-" + time.Now().Format("20060102-150405") + ".manifold")
			if w, ok := app.Window.GetByName(MainWindow); ok {
				dialog.AttachToWindow(w)
			}
			path, err := dialog.PromptForSingleSelection()
			if isDialogCancelled(err) {
				return "", nil
			}
			return path, err
		},
		choose: func() (string, error) {
			files, err := selectFiles(app, "Choose an encrypted Manifold backup", nil)
			if err != nil || len(files) == 0 {
				return "", err
			}
			return files[0], nil
		},
		folder: func() (string, error) { return selectFolder(app, "Choose a working folder for Manifold") },
		ask: func(ctx context.Context, message string) bool {
			return confirm(ctx, app, "Change desktop storage?", message, "Use on Next Launch")
		},
	}
}

// Backup creates a new encrypted database archive. Never replace an existing
// file, even if the native chooser has already confirmed an overwrite.
func (b *Backups) Backup(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !b.mu.TryLock() {
		return false, profile.ErrBusy
	}
	defer b.mu.Unlock()
	path, err := b.save()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err != nil {
		return false, errBackup
	}
	if path == "" {
		return false, nil
	}
	if !strings.EqualFold(filepath.Ext(path), ".manifold") {
		return false, errBackup
	}
	status, err := b.Status()
	if err != nil || status.LowSpace {
		return false, errBackup
	}
	root, err := profile.Directory()
	if err != nil {
		return false, errBackup
	}
	key, err := secrets.ProfileCodec()
	if err != nil {
		return false, errBackup
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp(root, ".backup-*")
	if err != nil {
		return false, errBackup
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "backup.db")
	if err := sqlite.Snapshot(ctx, status.Database, tmp); err != nil {
		return false, errBackup
	}
	if _, err = databases.PrepareRecovery(ctx, tmp, key); err != nil {
		if errors.Is(err, databases.ErrUnfinishedTasks) {
			return false, databases.ErrUnfinishedTasks
		}
		return false, errBackup
	}
	if sqlite.Inspect(ctx, tmp).State != sqlite.StateOK || hasJournal(tmp) {
		return false, errBackup
	}
	in, err := os.Open(tmp)
	if err != nil {
		return false, errBackup
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return false, errBackup
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, errBackup
	}
	err = sealArchive(ctx, key, out, in, info.Size(), time.Now().UTC())
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		_ = os.Remove(path)
		return false, errBackup
	}
	return true, nil
}

func hasJournal(path string) bool {
	for _, ext := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + ext); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// Restore verifies a disposable copy before offering to switch. The original
// stays at its current path and remains writable by this running process.
func (b *Backups) Restore(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !b.mu.TryLock() {
		return false, profile.ErrBusy
	}
	defer b.mu.Unlock()
	current, err := profile.NextLocations()
	if err != nil {
		return false, errLocation
	}
	path, err := b.choose()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err != nil {
		return false, errArchive
	}
	if path == "" {
		return false, nil
	}
	root, err := profile.Directory()
	if err != nil {
		return false, errLocation
	}
	key, err := secrets.ProfileCodec()
	if err != nil {
		return false, errArchive
	}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return false, errArchive
	}
	in, err := os.Open(path)
	if err != nil {
		return false, errArchive
	}
	defer in.Close()
	dir, err := os.MkdirTemp(root, ".restore-*")
	if err != nil {
		return false, errLocation
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "restore.db")
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, errLocation
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	created, err := openArchive(ctx, key, out, in)
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return false, errArchive
	}
	if sqlite.Inspect(ctx, tmp).State != sqlite.StateOK {
		return false, errArchive
	}
	counts, err := databases.PrepareRecovery(ctx, tmp, key)
	if err != nil || hasJournal(tmp) {
		return false, errArchive
	}
	check := sqlite.Inspect(ctx, tmp)
	if check.State != sqlite.StateOK {
		return false, errArchive
	}
	message := fmt.Sprintf("Backup from %s\n%s, %d tables, %d named secrets, %d stored artifacts.\n\nOn the next launch Manifold will use a separate copy. Schedules start paused. The current database, workspace files and provider settings stay in place.", created.Local().Format(time.RFC1123), formatBytes(check.SizeBytes), check.Tables, counts.Secrets, counts.Artifacts)
	if !b.ask(ctx, message) || ctx.Err() != nil {
		return false, nil
	}
	next := current
	next.Database = "restored-" + uuid.NewString() + ".db"
	next.Previous = profile.ActiveLocations().Database
	if next.Previous == "" {
		next.Previous = "manifold.db"
		if original, e := config.ConfiguredDatabase(); e != nil || original != "" {
			next.Previous = "configured"
		}
	}
	dest := filepath.Join(root, next.Database)
	if err := os.Rename(tmp, dest); err != nil {
		return false, errLocation
	}
	if profile.Schedule(current, next) != nil {
		_ = os.Remove(dest)
		return false, errLocation
	}
	return true, nil
}

func formatBytes(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }

// Rollback selects the preserved generation, or cancels a pending restore.
func (b *Backups) Rollback(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !b.mu.TryLock() {
		return false, profile.ErrBusy
	}
	defer b.mu.Unlock()
	next, err := profile.NextLocations()
	if err != nil {
		return false, errLocation
	}
	active := profile.ActiveLocations()
	target := next
	if next.Database != active.Database {
		target.Database, target.Previous = active.Database, active.Previous
	} else {
		if active.Previous == "" {
			return false, errLocation
		}
		root, err := profile.Directory()
		if err != nil {
			return false, errLocation
		}
		previous := active.Previous
		path := filepath.Join(root, active.Previous)
		if previous == "configured" {
			original, e := config.ConfiguredDatabase()
			if e != nil || original == "" {
				return false, errLocation
			}
			cfg, e := sqlite.NormalizeConfig(sqlite.Config{Path: original})
			if e != nil {
				return false, errLocation
			}
			path = cfg.Path
			previous = ""
		}
		if sqlite.CheckLocalOwners(ctx, path) != nil || sqlite.Inspect(ctx, path).State != sqlite.StateOK {
			return false, errLocation
		}
		target.Database, target.Previous = previous, active.Database
	}
	if !b.ask(ctx, "Use the prior database on the next launch? Both copies stay on disk. Previously enabled schedules on that database can resume.") || ctx.Err() != nil {
		return false, nil
	}
	if profile.Schedule(next, target) != nil {
		return false, errLocation
	}
	return true, nil
}
