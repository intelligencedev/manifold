package profile

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

// Locations are app-selected overrides. The default database and any
// restored generations always stay in the same profile directory.
type Locations struct {
	Database string `json:"database"`
	Previous string `json:"previous"`
	// ConfiguredPath is a guard, never an additional source of database
	// paths. It pins the legacy location across restore and rollback.
	ConfiguredPath string `json:"configuredPath,omitempty"`
	Workdir        string `json:"workdir"`
}

const locationsFile = "locations-v1.json"

func generation(name string) bool {
	if name == "" || name == "manifold.db" {
		return true
	}
	id, err := uuid.Parse(strings.TrimSuffix(strings.TrimPrefix(name, "restored-"), ".db"))
	return err == nil && name == "restored-"+id.String()+".db"
}

func (l Locations) valid() bool {
	return generation(l.Database) && (generation(l.Previous) || l.Previous == "configured") && (l.Workdir == "" || filepath.IsAbs(l.Workdir) && filepath.Clean(l.Workdir) == l.Workdir)
}

func readLocations(dir string) (Locations, error) {
	path := filepath.Join(dir, locationsFile)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Locations{}, nil
	}
	if err == nil && info.Mode().IsRegular() && info.Size() <= 65536 {
		raw, err := os.ReadFile(path)
		var loc *Locations
		if err == nil && json.Unmarshal(raw, &loc) == nil && loc != nil && loc.valid() {
			return *loc, nil
		}
	}
	return Locations{}, errors.New("cannot read saved storage locations")
}

// ActiveLocations is frozen before any application database opens.
func ActiveLocations() Locations {
	if s := desktop.Load(); s != nil {
		return s.locations
	}
	return Locations{}
}

// NextLocations returns the last complete choice saved under the launch lock.
func NextLocations() (Locations, error) {
	s := desktop.Load()
	if s == nil {
		return Locations{}, ErrBusy
	}
	s.lock.mu.Lock()
	defer s.lock.mu.Unlock()
	if s != desktop.Load() {
		return Locations{}, ErrBusy
	}
	return readLocations(s.path)
}

// Schedule changes the next launch only. Compare after a native prompt so
// confirming an old choice cannot silently undo a concurrent selection.
func Schedule(expected, next Locations) error {
	s := desktop.Load()
	if s == nil {
		return ErrBusy
	}
	s.lock.mu.Lock()
	defer s.lock.mu.Unlock()
	current, err := readLocations(s.path)
	if s != desktop.Load() || err != nil || current != expected || !next.valid() {
		return ErrBusy
	}
	if next.Database != "" && next.Database != current.Database {
		info, err := os.Lstat(filepath.Join(s.path, next.Database))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return errors.New("the selected database is unavailable")
		}
	}
	tmp, err := os.CreateTemp(s.path, ".locations-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(next)
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(s.path, locationsFile))
}
