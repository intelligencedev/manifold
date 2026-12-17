package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigYAMLBasicLoads(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	data, err := os.ReadFile(filepath.Join(repoRoot, "config.yaml.basic"))
	if err != nil {
		t.Fatalf("read config.yaml.basic: %v", err)
	}

	dir := profileDir(t)
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), data, 0o644); err != nil {
		t.Fatalf("write config.yaml: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() config.yaml.basic: %v", err)
	}
	if cfg.Workdir != filepath.Join(dir, "projects") {
		t.Fatalf("unexpected basic workdir: %q", cfg.Workdir)
	}
	if cfg.Memory.Enabled {
		t.Fatal("expected basic config to leave global memory disabled")
	}
}
