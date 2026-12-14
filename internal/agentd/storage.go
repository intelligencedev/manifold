package agentd

import (
	"manifold/internal/config"
	sqlitep "manifold/internal/persistence/sqlite"
	"manifold/internal/profile"
	"path/filepath"
)

// DatabasePath returns the SQLite file this profile is configured to use. When
// the configuration cannot be read it returns the default location, so that
// storage can still be checked while the app cannot start.
func DatabasePath() (string, error) {
	var path string
	if cfg, err := config.Load(); err == nil {
		path = cfg.Databases.SQLite.Path
	} else if active := profile.ActiveLocations(); active.Database != "" {
		dir, e := profile.Directory()
		if e != nil {
			return "", e
		}
		return filepath.Join(dir, active.Database), nil
	}
	normalized, err := sqlitep.NormalizeConfig(sqlitep.Config{Path: path})
	return normalized.Path, err
}
