package config

import (
	"fmt"
	"os"
	"path/filepath"

	"manifold/internal/profile"
)

const (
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

// ResolveConfigPath confines settings to regular files in the profile
// directory. Older installs also used the .yml extension. The working
// directory and the environment never choose a settings file.
func ResolveConfigPath() (path string, found bool, err error) {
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

// ConfigYAMLCandidates lists the legacy settings files in the profile.
func ConfigYAMLCandidates() []string {
	dir, err := DefaultConfigDir()
	if err != nil {
		return nil
	}
	return []string{filepath.Join(dir, "config.yaml"), filepath.Join(dir, "config.yml")}
}
