package credentials

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/secrets"
)

func TestNewFileStoreValidatesPaths(t *testing.T) {
	t.Parallel()

	store, err := NewFileStore("", "/tmp/key")
	require.Error(t, err)
	require.Nil(t, store)
	store, err = NewFileStore("/tmp/store", "")
	require.Error(t, err)
	require.Nil(t, store)
}

func TestFileStoreSaveAndLoad(t *testing.T) {
	directory := t.TempDir()
	storePath := filepath.Join(directory, "credentials.json")
	keyPath := filepath.Join(directory, "secret.key")
	t.Setenv(secrets.EnvKeyName, "")

	store, err := NewFileStore(storePath, keyPath)
	require.NoError(t, err)
	require.NoError(t, store.Save(" OpenRouter ", "router-secret"))

	credential, found, err := store.Load("openrouter")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "router-secret", credential)
	info, err := os.Stat(storePath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	raw, err := os.ReadFile(storePath)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "router-secret")
	var document credentialDocument
	require.NoError(t, json.Unmarshal(raw, &document))
	require.True(t, strings.HasPrefix(document.Credentials["openrouter"], "mfdsec:"))
}

func TestFileStoreMissingCredential(t *testing.T) {
	t.Parallel()

	store, err := NewFileStore(filepath.Join(t.TempDir(), "missing.json"), filepath.Join(t.TempDir(), "key"))
	require.NoError(t, err)
	credential, found, err := store.Load("openai")
	require.NoError(t, err)
	require.False(t, found)
	require.Empty(t, credential)
}

func TestFileStoreSaveIsStableForUnchangedCredential(t *testing.T) {
	directory := t.TempDir()
	storePath := filepath.Join(directory, "credentials.json")
	t.Setenv(secrets.EnvKeyName, "")
	store, err := NewFileStore(storePath, filepath.Join(directory, "secret.key"))
	require.NoError(t, err)
	require.NoError(t, store.Save("openai", "same-secret"))
	before, err := os.ReadFile(storePath)
	require.NoError(t, err)
	require.NoError(t, store.Save("openai", "same-secret"))
	after, err := os.ReadFile(storePath)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestFileStoreSaveReplacesUnreadableCredential(t *testing.T) {
	directory := t.TempDir()
	storePath := filepath.Join(directory, "credentials.json")
	keyPath := filepath.Join(directory, "secret.key")
	t.Setenv(secrets.EnvKeyName, "")
	require.NoError(t, os.WriteFile(storePath, []byte(`{
  "version": 1,
  "credentials": {
    "openrouter": "mfdsec:unreadable"
  }
}`), 0o600))
	store, err := NewFileStore(storePath, keyPath)
	require.NoError(t, err)

	require.NoError(t, store.Save("openrouter", "replacement-secret"))

	credential, found, err := store.Load("openrouter")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "replacement-secret", credential)
}

func TestFileStoreRejectsCorruptData(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	storePath := filepath.Join(directory, "credentials.json")
	require.NoError(t, os.WriteFile(storePath, []byte("not json"), 0o600))
	store, err := NewFileStore(storePath, filepath.Join(directory, "secret.key"))
	require.NoError(t, err)
	_, _, err = store.Load("openai")
	require.ErrorContains(t, err, "parse store")
}

func TestFileStoreLoadCredentialUpgradesV1(t *testing.T) {
	directory := t.TempDir()
	storePath := filepath.Join(directory, "credentials.json")
	keyPath := filepath.Join(directory, "secret.key")
	t.Setenv(secrets.EnvKeyName, "")

	store, err := NewFileStore(storePath, keyPath)
	require.NoError(t, err)
	codec, err := store.codec()
	require.NoError(t, err)
	sealed, err := codec.SealString("legacy-key", credentialAAD("openai"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(storePath, []byte(`{"version":1,"credentials":{"openai":"`+sealed+`"}}`), 0o600))

	cred, found, err := store.LoadCredential("openai")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, APIKeyCredential("legacy-key"), cred)

	var document credentialDocument
	raw, err := os.ReadFile(storePath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &document))
	require.Equal(t, credentialStoreVersion, document.Version)

	again, found, err := store.LoadCredential("openai")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, cred, again)
}

func TestFileStoreOAuthCredentialRoundTripAndLegacyLoadProtection(t *testing.T) {
	directory := t.TempDir()
	t.Setenv(secrets.EnvKeyName, "")
	store, err := NewFileStore(filepath.Join(directory, "credentials.json"), filepath.Join(directory, "secret.key"))
	require.NoError(t, err)

	want := Credential{
		Kind:         KindOAuth,
		AccessToken:  "access",
		RefreshToken: "refresh",
		IDToken:      "id",
		ExpiresAt:    time.Now().UTC().Round(0),
		Scope:        "openid email",
		AccountID:    "account",
		Email:        "person@example.com",
		OrgID:        "org",
		OrgName:      "Example",
	}
	require.NoError(t, store.SaveCredential("openai-account", want))
	got, found, err := store.LoadCredential("openai-account")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, want.Kind, got.Kind)
	require.Equal(t, want.AccessToken, got.AccessToken)
	require.True(t, want.ExpiresAt.Equal(got.ExpiresAt))
	require.Equal(t, want, got)

	key, found, err := store.Load("openai-account")
	require.NoError(t, err)
	require.False(t, found)
	require.Empty(t, key)
}

func TestCredentialExpired(t *testing.T) {
	now := time.Now()
	require.False(t, APIKeyCredential("key").Expired(now))
	require.True(t, Credential{Kind: KindOAuth}.Expired(now))
	require.True(t, Credential{Kind: KindOAuth, ExpiresAt: now}.Expired(now))
	require.False(t, Credential{Kind: KindOAuth, ExpiresAt: now.Add(time.Second)}.Expired(now))
}

func TestFileStoreRejectsNewerVersion(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "credentials.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"version":99,"credentials":{}}`), 0o600))
	store, err := NewFileStore(path, filepath.Join(directory, "secret.key"))
	require.NoError(t, err)
	_, _, err = store.LoadCredential("openai")
	require.ErrorContains(t, err, "newer Manifold build")
}

func TestFileStoreDeleteCredential(t *testing.T) {
	t.Setenv(secrets.EnvKeyName, "")
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.json")
	store, err := NewFileStore(path, filepath.Join(dir, "secret.key"))
	require.NoError(t, err)
	require.Error(t, store.DeleteCredential(" "))
	require.NoError(t, store.DeleteCredential("local"))
	require.NoFileExists(t, path)
	require.NoError(t, store.Save("local", "first"))
	require.NoError(t, store.Save("other", "second"))
	require.NoError(t, store.DeleteCredential(" LOCAL "))
	require.NoError(t, store.DeleteCredential("local"))
	_, found, err := store.LoadCredential("local")
	require.NoError(t, err)
	require.False(t, found)
	key, found, err := store.Load("other")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "second", key)
	require.NoError(t, os.WriteFile(path, []byte("broken"), 0600))
	require.Error(t, store.DeleteCredential("other"))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "broken", string(raw))
}

func TestFileStoreDetachLegacyKey(t *testing.T) {
	t.Setenv(secrets.EnvKeyName, "")
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.json")
	store, err := NewFileStore(path, filepath.Join(dir, "secret.key"))
	require.NoError(t, err)
	codec, err := store.codec()
	require.NoError(t, err)
	sealed, err := codec.SealString("legacy", credentialAAD("local"))
	require.NoError(t, err)
	doc := credentialDocument{Version: 1, Credentials: map[string]string{"local": sealed, "other": sealed}}
	require.NoError(t, store.write(doc))
	detached := Credential{Kind: KindDetachedAPIKey, APIKey: "legacy"}
	require.Error(t, store.SaveCredential("local", detached))
	before, found, err := store.read()
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, doc, before)
	delete(doc.Credentials, "other")
	require.NoError(t, store.write(doc))
	require.NoError(t, store.SaveCredential("local", detached))
	key, found, err := store.Load("local")
	require.NoError(t, err)
	require.False(t, found)
	require.Empty(t, key)
	got, found, err := store.LoadCredential("local")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, detached, got)
}

func TestFileStoreRejectsInvalidCredentials(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.json")
	store, err := NewFileStore(path, filepath.Join(dir, "secret.key"))
	require.NoError(t, err)
	require.Error(t, store.Save(" ", "key"))
	_, _, err = store.LoadCredential(" ")
	require.Error(t, err)
	for _, cred := range []Credential{{Kind: "unknown"}, {Kind: KindAPIKey}, {Kind: KindDetachedAPIKey, APIKey: " "}, {Kind: KindOAuth}} {
		require.Error(t, store.SaveCredential("local", cred))
	}
	require.NoFileExists(t, path)
}
