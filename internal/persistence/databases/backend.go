package databases

import (
	"fmt"
	"strings"

	"manifold/internal/config"
)

const (
	backendSQLite = "sqlite"
	backendMemory = "memory"
	backendNone   = "none"
	// backendLegacy stands for every retired database service.
	backendLegacy = "legacy"
)

// backends holds the storage resolved for each family of data. defaults covers
// everything without a setting of its own.
type backends struct {
	defaults, search, vector, graph, chat string
}

func (b backends) needsSQLite() bool {
	return b.defaults == backendSQLite || b.search == backendSQLite || b.vector == backendSQLite ||
		b.graph == backendSQLite || b.chat == backendSQLite
}

// LegacyStorageError reports a profile that keeps data in a database service
// this version no longer reads. Starting on a new local database instead would
// look like data loss, so the profile stays as it is.
type LegacyStorageError struct {
	// Families names the affected kinds of data in display order.
	Families []string
}

func (e *LegacyStorageError) Error() string {
	return fmt.Sprintf("this profile keeps its %s in an external database, which this version of Manifold cannot open. "+
		"Nothing was changed. Use the previous version to reach that data until it has been moved to local storage",
		strings.Join(e.Families, ", "))
}

// CheckStorage reports whether NewManager would accept the storage settings
// without opening anything. A retired service yields a *LegacyStorageError.
func CheckStorage(cfg config.DBConfig) error {
	_, err := resolveBackends(cfg)
	return err
}

// resolveBackends applies the inheritance that existing profiles rely on: a
// family without its own backend follows the default one, an address alone
// selects the external database, and auto preferred an address over SQLite.
func resolveBackends(cfg config.DBConfig) (backends, error) {
	return resolveStorage(cfg, false)
}

// CheckDesktopStorage is the desktop launch preflight. An explicit local
// backend with an old address is ambiguous. Never provision a replacement
// database or key until the user has resolved the source of their data.
func CheckDesktopStorage(cfg config.DBConfig) error {
	_, err := resolveStorage(cfg, true)
	return err
}

func resolveStorage(cfg config.DBConfig, desktop bool) (backends, error) {
	root := strings.ToLower(strings.TrimSpace(cfg.Backend))
	if root == "" && strings.TrimSpace(cfg.DefaultDSN) != "" {
		root = "postgres"
	}
	var result backends
	var legacy []string
	families := []struct {
		name, label, backend, dsn string
		result                    *string
	}{
		{"default", "agents, projects, schedules, settings, trust budgets and constitution versions", "", cfg.DefaultDSN, &result.defaults},
		{"chat", "conversations", cfg.Chat.Backend, cfg.Chat.DSN, &result.chat},
		{"search", "search index", cfg.Search.Backend, cfg.Search.DSN, &result.search},
		{"vector", "embeddings", cfg.Vector.Backend, cfg.Vector.DSN, &result.vector},
		{"graph", "knowledge graph", cfg.Graph.Backend, cfg.Graph.DSN, &result.graph},
	}
	for _, family := range families {
		name := strings.ToLower(strings.TrimSpace(family.backend))
		if name == "" {
			name = root
		}
		hasDSN := strings.TrimSpace(family.dsn) != "" || strings.TrimSpace(cfg.DefaultDSN) != ""
		backend, err := resolveBackend(family.name, name, hasDSN)
		if err != nil {
			if desktop {
				return backends{}, fmt.Errorf("unsupported %s backend", family.name)
			}
			return backends{}, err
		}
		if backend == backendLegacy || (desktop && strings.TrimSpace(family.dsn) != "") {
			legacy = append(legacy, family.label)
		}
		*family.result = backend
	}
	if len(legacy) > 0 {
		return backends{}, &LegacyStorageError{Families: legacy}
	}
	return result, nil
}

func resolveBackend(family, name string, hasDSN bool) (string, error) {
	switch name {
	case "", backendSQLite:
		return backendSQLite, nil
	case "auto":
		if hasDSN {
			return backendLegacy, nil
		}
		return backendSQLite, nil
	case "postgres", "postgresql", "pg":
		return backendLegacy, nil
	case "pgvector", "qdrant":
		if family == "vector" {
			return backendLegacy, nil
		}
	case backendMemory:
		// Only the default family looked past this setting to an address.
		if family == "default" && hasDSN {
			return backendLegacy, nil
		}
		return backendMemory, nil
	case backendNone, "disabled":
		if family == "default" && hasDSN {
			return backendLegacy, nil
		}
		return backendNone, nil
	}
	return "", fmt.Errorf("unsupported %s backend: %s", family, name)
}
