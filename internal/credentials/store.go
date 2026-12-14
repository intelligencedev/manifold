package credentials

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"manifold/internal/secrets"
)

const (
	credentialStoreVersion    = 2
	credentialStoreMinVersion = 1
)

type credentialDocument struct {
	Version     int               `json:"version"`
	Credentials map[string]string `json:"credentials"`
}

// FileStore persists primary-provider credentials as encrypted, user-only data.
type FileStore struct {
	mu      sync.Mutex
	path    string
	keyPath string
}

// NewFileStore constructs an encrypted credential store backed by path and the
// existing Manifold secrets key at keyPath.
func NewFileStore(path, keyPath string) (*FileStore, error) {
	path = strings.TrimSpace(path)
	keyPath = strings.TrimSpace(keyPath)
	if path == "" {
		return nil, fmt.Errorf("credentials: store path is required")
	}
	if keyPath == "" {
		return nil, fmt.Errorf("credentials: key path is required")
	}
	return &FileStore{path: path, keyPath: keyPath}, nil
}

// Load returns an API key for provider. Detached and OAuth records appear
// absent so legacy callers cannot accidentally send bearer tokens as API keys.
func (s *FileStore) Load(provider string) (string, bool, error) {
	cred, found, err := s.LoadCredential(provider)
	if err != nil || !found || cred.Kind != KindAPIKey {
		return "", false, err
	}
	return cred.APIKey, true, nil
}

// LoadCredential returns the decrypted credential for provider. A v1 record is
// lazily upgraded after a successful read; an upgrade failure does not hide the
// usable in-memory credential.
func (s *FileStore) LoadCredential(provider string) (Credential, bool, error) {
	provider = normalizeProvider(provider)
	if provider == "" {
		return Credential{}, false, fmt.Errorf("credentials: provider is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	document, found, err := s.read()
	if err != nil || !found {
		return Credential{}, false, err
	}
	sealed := strings.TrimSpace(document.Credentials[provider])
	if sealed == "" {
		return Credential{}, false, nil
	}
	codec, err := s.codec()
	if err != nil {
		return Credential{}, false, err
	}
	plaintext, err := codec.OpenString(sealed, credentialAAD(provider))
	if err != nil {
		return Credential{}, false, fmt.Errorf("credentials: decrypt %s credential: %w", provider, err)
	}
	cred, err := decodeCredential(document.Version, plaintext)
	if err != nil {
		return Credential{}, false, err
	}
	if document.Version < credentialStoreVersion {
		_ = s.upgradeLocked(document, codec)
	}
	return cred, cred.Valid(), nil
}

// Save persists an API-key credential for existing callers.
func (s *FileStore) Save(provider, credential string) error {
	return s.SaveCredential(provider, APIKeyCredential(credential))
}

// SaveCredential encrypts and atomically persists cred for provider.
func (s *FileStore) SaveCredential(provider string, cred Credential) error {
	provider = normalizeProvider(provider)
	if provider == "" {
		return fmt.Errorf("credentials: provider is required")
	}
	if !cred.Valid() {
		return fmt.Errorf("credentials: valid credential is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	document, found, err := s.read()
	if err != nil {
		return err
	}
	if !found {
		document = credentialDocument{Version: credentialStoreVersion, Credentials: map[string]string{}}
	}
	if document.Credentials == nil {
		document.Credentials = map[string]string{}
	}

	codec, err := s.codec()
	if err != nil {
		return err
	}
	if document.Version < credentialStoreVersion && cred.Kind != KindAPIKey {
		if err := s.upgradeLocked(document, codec); err != nil {
			return err
		}
		document, _, err = s.read()
		if err != nil {
			return err
		}
	}
	if existing := strings.TrimSpace(document.Credentials[provider]); existing != "" {
		plaintext, openErr := codec.OpenString(existing, credentialAAD(provider))
		if openErr == nil {
			existingCredential, decodeErr := decodeCredential(document.Version, plaintext)
			if decodeErr == nil && existingCredential == cred {
				return nil
			}
		}
	}
	plaintext, err := encodeCredential(cred)
	if err != nil {
		return err
	}
	if document.Version < credentialStoreVersion {
		// Preserve v1 compatibility for API-key-only stores until a successful
		// LoadCredential upgrades every entry together.
		plaintext = cred.APIKey
	}
	sealed, err := codec.SealString(plaintext, credentialAAD(provider))
	if err != nil {
		return fmt.Errorf("credentials: encrypt %s credential: %w", provider, err)
	}
	document.Credentials[provider] = sealed
	return s.write(document)
}

// DeleteCredential removes a provider credential without affecting others.
func (s *FileStore) DeleteCredential(provider string) error {
	provider = normalizeProvider(provider)
	if provider == "" {
		return fmt.Errorf("credentials: provider is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	document, found, err := s.read()
	if err != nil || !found {
		return err
	}
	if _, ok := document.Credentials[provider]; !ok {
		return nil
	}
	delete(document.Credentials, provider)
	return s.write(document)
}

func (s *FileStore) codec() (secrets.Codec, error) {
	if _, err := secrets.EnsurePersistentKey(s.keyPath); err != nil {
		return nil, fmt.Errorf("credentials: load secrets key: %w", err)
	}
	codec, err := secrets.NewCodecFromEnv()
	if err != nil {
		return nil, fmt.Errorf("credentials: initialize encryption: %w", err)
	}
	return codec, nil
}

func (s *FileStore) read() (credentialDocument, bool, error) {
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return credentialDocument{}, false, nil
	}
	if err != nil {
		return credentialDocument{}, false, fmt.Errorf("credentials: read store: %w", err)
	}
	var document credentialDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return credentialDocument{}, false, fmt.Errorf("credentials: parse store: %w", err)
	}
	if document.Version < credentialStoreMinVersion || document.Version > credentialStoreVersion {
		return credentialDocument{}, false, fmt.Errorf("credentials: unsupported store version %d (supported %d..%d; the store may have been written by a newer Manifold build)", document.Version, credentialStoreMinVersion, credentialStoreVersion)
	}
	return document, true, nil
}

func decodeCredential(version int, plaintext string) (Credential, error) {
	plaintext = strings.TrimSpace(plaintext)
	if plaintext == "" {
		return Credential{}, nil
	}
	if version < credentialStoreVersion {
		return APIKeyCredential(plaintext), nil
	}
	var cred Credential
	if err := json.Unmarshal([]byte(plaintext), &cred); err != nil {
		return Credential{}, fmt.Errorf("credentials: decode credential payload: %w", err)
	}
	if cred.Kind == "" {
		cred.Kind = KindAPIKey
	}
	return cred, nil
}

func encodeCredential(cred Credential) (string, error) {
	data, err := json.Marshal(cred)
	if err != nil {
		return "", fmt.Errorf("credentials: encode credential payload: %w", err)
	}
	return string(data), nil
}

// upgradeLocked rewrites every v1 entry as a v2 payload. It aborts before
// writing if any entry cannot be decrypted or decoded, preserving all data.
func (s *FileStore) upgradeLocked(document credentialDocument, codec secrets.Codec) error {
	if document.Version >= credentialStoreVersion {
		return nil
	}
	upgraded := credentialDocument{Version: credentialStoreVersion, Credentials: make(map[string]string, len(document.Credentials))}
	for provider, sealed := range document.Credentials {
		plaintext, err := codec.OpenString(sealed, credentialAAD(provider))
		if err != nil {
			return fmt.Errorf("credentials: upgrade decrypt %s: %w", provider, err)
		}
		cred, err := decodeCredential(document.Version, plaintext)
		if err != nil {
			return err
		}
		payload, err := encodeCredential(cred)
		if err != nil {
			return err
		}
		newSealed, err := codec.SealString(payload, credentialAAD(provider))
		if err != nil {
			return fmt.Errorf("credentials: upgrade encrypt %s: %w", provider, err)
		}
		upgraded.Credentials[provider] = newSealed
	}
	return s.write(upgraded)
}

func (s *FileStore) write(document credentialDocument) error {
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return fmt.Errorf("credentials: encode store: %w", err)
	}
	directory := filepath.Dir(s.path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("credentials: create store directory: %w", err)
	}
	temporary, err := os.CreateTemp(directory, ".credentials-*")
	if err != nil {
		return fmt.Errorf("credentials: create temporary store: %w", err)
	}
	temporaryPath := temporary.Name()
	committed := false
	defer func() {
		_ = temporary.Close()
		if !committed {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err := temporary.Chmod(0o600); err != nil {
		return fmt.Errorf("credentials: secure temporary store: %w", err)
	}
	if _, err := temporary.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("credentials: write temporary store: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("credentials: sync temporary store: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("credentials: close temporary store: %w", err)
	}
	if err := os.Rename(temporaryPath, s.path); err != nil {
		return fmt.Errorf("credentials: commit store: %w", err)
	}
	committed = true
	return nil
}

func normalizeProvider(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider))
}

func credentialAAD(provider string) string {
	return "manifold/primary-llm/" + provider
}
