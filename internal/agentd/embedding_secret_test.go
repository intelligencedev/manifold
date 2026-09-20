package agentd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	yaml "gopkg.in/yaml.v3"

	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
)

func newTestSecretsStore(t *testing.T, name, value string) persist.NamedSecretsStore {
	t.Helper()
	store := databases.NewNamedSecretsStore(nil)
	ctx := context.Background()
	if err := store.Init(ctx); err != nil {
		t.Fatalf("init secrets store: %v", err)
	}
	if _, err := store.Upsert(ctx, systemUserID, persist.NamedSecret{Name: name}, value); err != nil {
		t.Fatalf("seed secret: %v", err)
	}
	return store
}

func TestResolveEmbeddingAPIKey_LoadsSelectedSecret(t *testing.T) {
	t.Parallel()

	store := newTestSecretsStore(t, "EMBED_KEY", "sk-embed-value")
	cfg := &config.Config{}
	cfg.Embedding.APIKeySecret = "EMBED_KEY"

	resolveEmbeddingAPIKey(context.Background(), store, cfg)

	if cfg.Embedding.APIKey != "sk-embed-value" {
		t.Fatalf("expected the secret value to be loaded, got %q", cfg.Embedding.APIKey)
	}
}

// A missing secret must not blank an endpoint that still has an inline key.
func TestResolveEmbeddingAPIKey_KeepsInlineKeyWhenSecretMissing(t *testing.T) {
	t.Parallel()

	store := newTestSecretsStore(t, "OTHER", "value")
	cfg := &config.Config{}
	cfg.Embedding.APIKeySecret = "NOT_DEFINED"
	cfg.Embedding.APIKey = "legacy-inline"

	resolveEmbeddingAPIKey(context.Background(), store, cfg)

	if cfg.Embedding.APIKey != "legacy-inline" {
		t.Fatalf("inline key was clobbered by a missing secret: %q", cfg.Embedding.APIKey)
	}
}

func TestResolveZeroMemAPIKey_LoadsSelectedSecret(t *testing.T) {
	t.Parallel()

	store := newTestSecretsStore(t, "JEV_KEY", "jev-secret")
	cfg := &config.Config{}
	cfg.Memory.ZeroMem.APIKeySecret = "JEV_KEY"

	resolveZeroMemAPIKey(context.Background(), store, cfg)

	if cfg.Memory.ZeroMem.APIKey != "jev-secret" {
		t.Fatalf("expected Jev key to be loaded, got %q", cfg.Memory.ZeroMem.APIKey)
	}
}

// Selecting a secret must persist the reference only. The resolved plaintext
// lives in cfg.Embedding.APIKey at runtime and must never reach config.yaml.
func TestPersistToConfigYAML_WritesSecretReferenceNotThePlaintextKey(t *testing.T) {
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)
	if err := os.WriteFile(filepath.Join(tmpDir, "config.yaml"), []byte("embedding:\n  apiKey: old-inline-key\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg := &config.Config{}
	settings := agentdSettings{
		EmbedBaseURL:      "https://embed.example",
		EmbedModel:        "text-embedding-3-small",
		EmbedAPIKeySecret: "EMBED_KEY",
	}
	if err := applyAgentdSettings(cfg, settings); err != nil {
		t.Fatalf("applyAgentdSettings: %v", err)
	}
	if cfg.Embedding.APIKeySecret != "EMBED_KEY" {
		t.Fatalf("expected the secret reference to be applied, got %q", cfg.Embedding.APIKeySecret)
	}
	// Simulate the handler resolving the secret into the live config.
	cfg.Embedding.APIKey = "sk-resolved-plaintext"

	if err := persistToConfigYAML(cfg, settings); err != nil {
		t.Fatalf("persistToConfigYAML: %v", err)
	}

	contents, err := os.ReadFile(filepath.Join(tmpDir, "config.yaml"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(string(contents), "sk-resolved-plaintext") {
		t.Fatalf("resolved secret leaked into config.yaml:\n%s", contents)
	}
	var root map[string]any
	if err := yaml.Unmarshal(contents, &root); err != nil {
		t.Fatalf("parse config: %v", err)
	}
	embedding, ok := root["embedding"].(map[string]any)
	if !ok {
		t.Fatalf("embedding block missing: %#v", root)
	}
	if embedding["apiKeySecret"] != "EMBED_KEY" {
		t.Fatalf("expected apiKeySecret reference, got %#v", embedding["apiKeySecret"])
	}
	if embedding["apiKey"] != "" {
		t.Fatalf("expected the stale inline key to be cleared, got %#v", embedding["apiKey"])
	}
}
