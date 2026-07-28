package config

import (
	"path/filepath"
	"testing"
)

func TestDefaultCredentialsPathUsesManifoldHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got, want := DefaultCredentialsPath(), filepath.Join(home, ".manifold", "credentials.json"); got != want {
		t.Fatalf("DefaultCredentialsPath() = %q, want %q", got, want)
	}
}
