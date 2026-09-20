package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEnvUsesDesktopPathAndDevelopmentOverride(t *testing.T) {
	t.Chdir(t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TYPESAFE_API_KEY", "")

	manifoldDir := filepath.Join(home, ".manifold")
	if err := os.MkdirAll(manifoldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manifoldDir, ".env"), []byte("TYPESAFE_API_KEY=desktop-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".env", []byte("TYPESAFE_API_KEY=development-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := LoadEnv(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("TYPESAFE_API_KEY"); got != "development-key" {
		t.Fatalf("TYPESAFE_API_KEY = %q, want development-key", got)
	}
}

func TestLoadEnvUsesDesktopPathForFinderStyleLaunch(t *testing.T) {
	t.Chdir(t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TYPESAFE_API_KEY", "")

	manifoldDir := filepath.Join(home, ".manifold")
	if err := os.MkdirAll(manifoldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manifoldDir, ".env"), []byte("TYPESAFE_API_KEY=desktop-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := LoadEnv(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("TYPESAFE_API_KEY"); got != "desktop-key" {
		t.Fatalf("TYPESAFE_API_KEY = %q, want desktop-key", got)
	}
}
