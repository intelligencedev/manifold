package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"manifold/internal/profile"
)

const (
	// EnvConfigPath overrides the resolved configuration file path when set.
	EnvConfigPath = "MANIFOLD_CONFIG"
	// PreferPort is the preferred HTTP listen port for desktop and local installs.
	PreferPort = 32180
)

// DefaultConfigDir returns the app directory pinned by the desktop host.
func DefaultConfigDir() (string, error) { return profile.Directory() }

// DefaultConfigPath returns the stable desktop config path (~/.manifold/config.yaml).
func DefaultConfigPath() string {
	dir, err := DefaultConfigDir()
	if err != nil {
		return "config.yaml"
	}
	return filepath.Join(dir, "config.yaml")
}

// DefaultEnvPath returns the stable desktop environment file path
// (~/.manifold/.env). A repository-local .env remains supported for local
// development, but packaged desktop launches should use this path.
func DefaultEnvPath() string {
	dir, err := DefaultConfigDir()
	if err != nil {
		return ".env"
	}
	return filepath.Join(dir, ".env")
}

// DefaultLogPath returns the conventional log file path under ~/.manifold/logs
// for deployments that explicitly opt into file logging.
func DefaultLogPath() string {
	dir, err := DefaultConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "logs", "manifold.log")
}

// DefaultSecretsKeyPath returns the persisted secrets-key file path
// (~/.manifold/secret.key) used to auto-provision MANIFOLD_SECRETS_KEY on first
// run. Returns "" when the home directory is unavailable.
func DefaultSecretsKeyPath() string {
	dir, err := DefaultConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "secret.key")
}

// DefaultCredentialsPath returns the encrypted primary-provider credential
// store path under ~/.manifold.
func DefaultCredentialsPath() string {
	dir, err := DefaultConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "credentials.json")
}

// EnsureManifoldHome creates ~/.manifold and commonly used subdirectories.
func EnsureManifoldHome() (string, error) {
	dir, err := DefaultConfigDir()
	if err != nil {
		return "", err
	}
	for _, sub := range []string{"", "projects", "logs"} {
		path := dir
		if sub != "" {
			path = filepath.Join(dir, sub)
		}
		if err := os.MkdirAll(path, 0o755); err != nil {
			return "", fmt.Errorf("create %s: %w", path, err)
		}
	}
	return dir, nil
}

// ResolveConfigPath confines the desktop to regular files in its pinned
// directory. Older installs also used the .yml extension. Only standalone
// processes may search the working directory or use an environment override.
func ResolveConfigPath() (path string, found bool, err error) {
	if profile.DesktopActive() {
		for _, name := range ConfigYAMLCandidates() {
			info, err := os.Lstat(name)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return "", false, err
			}
			if !info.Mode().IsRegular() {
				return "", false, fmt.Errorf("desktop settings must be a regular file")
			}
			return name, true, nil
		}
		return DefaultConfigPath(), false, nil
	}
	override := strings.TrimSpace(os.Getenv(EnvConfigPath))
	if override != "" {
		info, statErr := os.Stat(override)
		if statErr == nil {
			if info.IsDir() {
				return "", false, fmt.Errorf("configuration path must be a file: %s", override)
			}
			return override, true, nil
		}
		if !os.IsNotExist(statErr) {
			return "", false, fmt.Errorf("stat %s: %w", override, statErr)
		}
		// Treat explicit override as the write destination even if missing.
		return override, false, nil
	}

	path, found, err = findFirstFile(ConfigYAMLCandidates()...)
	if err != nil {
		return "", false, err
	}
	if found {
		return path, true, nil
	}
	return DefaultConfigPath(), false, nil
}

// ConfigYAMLCandidates lists candidate path strings used by legacy helpers / tests.
func ConfigYAMLCandidates() []string {
	var candidates []string
	if !profile.DesktopActive() {
		candidates = []string{"config.yaml", "config.yml"}
	}
	if dir, err := DefaultConfigDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(dir, "config.yaml"),
			filepath.Join(dir, "config.yml"),
		)
	}
	return candidates
}
