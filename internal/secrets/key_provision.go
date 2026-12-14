package secrets

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"manifold/internal/profile"
)

// EnsurePersistentKey guarantees a usable MANIFOLD_SECRETS_KEY is available in
// the process environment so database-backed secret storage can initialize on a
// fresh install without a manual setup step.
//
// Desktop profiles only read their own key file and never export its value.
// Precedence for standalone processes:
//  1. If MANIFOLD_SECRETS_KEY is already set (non-empty), it is left untouched
//     and no file is written or read.
//  2. Otherwise the key is loaded from keyPath, generating and persisting a new
//     random 32-byte key (0600) when the file is absent or empty.
//
// The resolved key is exported into the process environment via os.Setenv so
// later callers of NewCodecFromEnv succeed. created reports whether a new key
// file was generated (true only on first-run provisioning).
func EnsurePersistentKey(keyPath string) (created bool, err error) {
	if profile.DesktopActive() {
		return ensureLocalKey(keyPath)
	}
	if strings.TrimSpace(os.Getenv(EnvKeyName)) != "" {
		return false, nil
	}
	if strings.TrimSpace(keyPath) == "" {
		return false, fmt.Errorf("secrets key path is empty")
	}

	// Reuse an existing on-disk key when present so encrypted rows stay readable.
	if data, readErr := os.ReadFile(keyPath); readErr == nil {
		if existing := strings.TrimSpace(string(data)); existing != "" {
			if err := os.Setenv(EnvKeyName, existing); err != nil {
				return false, fmt.Errorf("set %s: %w", EnvKeyName, err)
			}
			return false, nil
		}
		// File exists but is empty; fall through and regenerate.
	} else if !os.IsNotExist(readErr) {
		return false, fmt.Errorf("read %s: %w", keyPath, readErr)
	}

	raw := make([]byte, keySize)
	if _, err := rand.Read(raw); err != nil {
		return false, fmt.Errorf("generate secrets key: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(raw)

	if dir := filepath.Dir(keyPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return false, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(keyPath, []byte(encoded+"\n"), 0o600); err != nil {
		return false, fmt.Errorf("write %s: %w", keyPath, err)
	}
	if err := os.Setenv(EnvKeyName, encoded); err != nil {
		return false, fmt.Errorf("set %s: %w", EnvKeyName, err)
	}
	return true, nil
}

// NewStorageCodec reads the key for the active profile without publishing a
// newly created local key in the environment inherited by child processes.
func NewStorageCodec() (Codec, error) {
	if !profile.DesktopActive() {
		return NewCodecFromEnv()
	}
	root, err := profile.Directory()
	if err != nil {
		return nil, err
	}
	return localCodec(filepath.Join(root, "secret.key"))
}

func localCodec(path string) (Codec, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1024 {
		return nil, errors.New("invalid profile key file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	codec, err := decodeKey(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, errors.New("cannot unlock this profile with its saved key")
	}
	return codec, nil
}

func ensureLocalKey(path string) (bool, error) {
	root, err := profile.Directory()
	if err != nil || path != filepath.Join(root, "secret.key") {
		return false, errors.New("unexpected local key location")
	}
	if _, err := localCodec(path); !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for _, file := range []string{"credentials.json", "manifold.db", "settings.json"} {
		if _, err := os.Lstat(filepath.Join(root, file)); !errors.Is(err, os.ErrNotExist) {
			return false, errors.New("this profile is missing its original key")
		}
	}
	raw := make([]byte, keySize)
	if _, err := rand.Read(raw); err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false, err
	}
	_, err = f.WriteString(base64.StdEncoding.EncodeToString(raw) + "\n")
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return false, err
	}
	return true, nil
}

// ProfileCodec reads the existing key without creating or publishing it.
// Recovery must also work before environment provisioning at startup.
func ProfileCodec() (Codec, error) {
	root, err := profile.Directory()
	if err != nil {
		return nil, err
	}
	return localCodec(filepath.Join(root, "secret.key"))
}
