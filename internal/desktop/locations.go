package desktop

import (
	"context"
	"os"
	"path/filepath"

	"manifold/internal/config"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/profile"
)

// StorageStatus is visible only inside Settings.
type StorageStatus struct {
	Database    string `json:"database"`
	Workdir     string `json:"workdir"`
	NextWorkdir string `json:"nextWorkdir"`
	FreeBytes   uint64 `json:"freeBytes"`
	LowSpace    bool   `json:"lowSpace"`
	Pending     bool   `json:"pending"`
	CanRollback bool   `json:"canRollback"`
}

// Status describes the current launch and any pending change.
func (b *Backups) Status() (StorageStatus, error) {
	var status StorageStatus
	next, err := profile.NextLocations()
	if err != nil {
		return status, errLocation
	}
	active := profile.ActiveLocations()
	cfg, err := config.Load()
	if err != nil {
		return status, errLocation
	}
	db, err := sqlite.NormalizeConfig(sqlite.Config{Path: cfg.Databases.SQLite.Path})
	if err != nil {
		return status, errLocation
	}
	status.Database = db.Path
	status.Workdir = cfg.Workdir
	status.NextWorkdir = next.Workdir
	status.Pending = active != next
	status.CanRollback = next.Database != active.Database || active.Previous != ""
	root, err := profile.Directory()
	if err != nil {
		return status, errLocation
	}
	status.FreeBytes, err = profile.AvailableBytes(root)
	// Allow for a private copy, the expanded archive and a small reserve.
	var need uint64 = 64 << 20
	for _, suffix := range []string{"", "-wal"} {
		if info, err := os.Stat(db.Path + suffix); err == nil {
			need += 3 * uint64(info.Size())
		}
	}
	status.LowSpace = err == nil && status.FreeBytes < need
	return status, nil
}

// ChooseWorkspace changes only the default working folder. Never grant
// project tools access to the profile itself, its parents or a disk root.
func (b *Backups) ChooseWorkspace(ctx context.Context) (bool, error) {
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
	path, err := b.folder()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err != nil {
		return false, errLocation
	}
	if path == "" {
		return false, nil
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(path) || filepath.Dir(path) == path {
		return false, errLocation
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return false, errLocation
	}
	root, err := profile.Directory()
	if err != nil {
		return false, errLocation
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return false, errLocation
	}
	projects := filepath.Join(root, "projects")
	if profile.Isolated() {
		root = filepath.Dir(root)
	}
	rel, err := filepath.Rel(path, root)
	if err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return false, errLocation
	}
	rel, err = filepath.Rel(root, path)
	if err == nil && filepath.IsLocal(rel) && path != projects {
		return false, errLocation
	}
	if !b.ask(ctx, "Use this folder for new work on the next launch? Existing project files will stay where they are.\n\n"+path) || ctx.Err() != nil {
		return false, nil
	}
	next := current
	next.Workdir = path
	if profile.Schedule(current, next) != nil {
		return false, errLocation
	}
	return true, nil
}
