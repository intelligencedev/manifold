package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The unsandboxed launch mode cannot undo an Apple App Sandbox container: a
// build packaged with com.apple.security.app-sandbox would re-confine agents to
// its container regardless of exec.sandbox.mode. Manifold ships without that
// entitlement by design. This guard fails if it is ever introduced by accident.
func TestMacOSEntitlementsDoNotEnableAppSandbox(t *testing.T) {
	path := filepath.Join("packaging", "darwin", "Manifold.entitlements")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read entitlements: %v", err)
	}
	content := string(data)
	for _, forbidden := range []string{
		"com.apple.security.app-sandbox",
		"com.apple.security.files.user-selected.read-write",
	} {
		if strings.Contains(content, forbidden) {
			t.Fatalf("entitlements must not include %s (it would re-confine agents regardless of exec.sandbox.mode):\n%s", forbidden, content)
		}
	}
}
