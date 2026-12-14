package webui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPackagedBuildNeedsTheBuiltFrontend compiles a copy of this package the
// way the packaging scripts do. A packaged app must never fall back to the
// placeholder page.
func TestPackagedBuildNeedsTheBuiltFrontend(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go tool is not available")
	}
	t.Parallel()
	dir := t.TempDir()
	sources, err := filepath.Glob("*.go")
	require.NoError(t, err)
	for _, name := range append(sources, filepath.Join("placeholder_dist", "index.html")) {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		content, err := os.ReadFile(name)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), content, 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module webuicopy\n\ngo 1.26\n"), 0o600))
	build := func(tags string) (string, error) {
		cmd := exec.Command("go", "build", "-tags", tags, ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")
		output, err := cmd.CombinedOutput()
		return string(output), err
	}

	output, err := build("")
	require.NoError(t, err, output)
	for _, tags := range []string{"production", "forge", "forge,production", "dev,production"} {
		output, err = build(tags)
		require.Error(t, err, tags)
		assert.Contains(t, output, "dist/*", tags)
	}

	require.NoError(t, os.MkdirAll(filepath.Join(dir, "dist", "assets"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dist", "index.html"), []byte("<html></html>"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dist", "assets", "index.js"), []byte("1"), 0o600))
	output, err = build("production")
	require.NoError(t, err, output)
}
