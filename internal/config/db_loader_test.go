package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_DatabasesFromYAML(t *testing.T) {
	tmpDir := profileDir(t)

	configText := `workdir: .
llm_client:
  provider: openai
  openai:
    apiKey: "dummy"
databases:
  defaultDSN: "postgres://user:pass@localhost:5432/manifold?sslmode=disable"
  search:
    backend: postgres
    dsn: "postgres://user:pass@localhost:5432/manifold?sslmode=disable"
    index: docs
  vector:
    backend: postgres
    dsn: "postgres://user:pass@localhost:5432/manifold?sslmode=disable"
    index: vectors
    dimensions: 3
    metric: cosine
  graph:
    backend: postgres
    dsn: "postgres://user:pass@localhost:5432/manifold?sslmode=disable"
  chat:
    backend: postgres
    dsn: "postgres://user:pass@localhost:5432/manifold?sslmode=disable"
`
	if err := os.WriteFile(filepath.Join(tmpDir, "config.yaml"), []byte(configText), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.Databases.Search.Backend != "postgres" || cfg.Databases.Search.Index != "docs" {
		t.Fatalf("unexpected search cfg: %+v", cfg.Databases.Search)
	}
	if cfg.Databases.Vector.Dimensions != 3 || cfg.Databases.Vector.Metric != "cosine" {
		t.Fatalf("unexpected vector cfg: %+v", cfg.Databases.Vector)
	}
	if cfg.Databases.Graph.Backend != "postgres" {
		t.Fatalf("expected graph backend postgres, got %q", cfg.Databases.Graph.Backend)
	}
	if cfg.Databases.Chat.DSN != "postgres://user:pass@localhost:5432/manifold?sslmode=disable" {
		t.Fatalf("unexpected chat dsn: %q", cfg.Databases.Chat.DSN)
	}
}
