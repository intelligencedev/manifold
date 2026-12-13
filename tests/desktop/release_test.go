package desktop

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// releaseAppEnv names an installed or packaged release executable to inspect.
const releaseAppEnv = "MANIFOLD_DESKTOP_APP"

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	return root
}

// TestReleaseBuildExcludesTestSupport resolves the app's packages and files
// for each platform without compiling them.
func TestReleaseBuildExcludesTestSupport(t *testing.T) {
	const adapter = "manifold/internal/desktoptest"
	tests := []struct {
		tags string
		want bool
	}{
		{releaseTags, false},
		{releaseTags + "," + testTag, true},
	}
	for _, goos := range []string{"darwin", "windows"} {
		for _, test := range tests {
			t.Run(goos+" "+test.tags, func(t *testing.T) {
				list := exec.Command("go", "list", "-deps", "-json=ImportPath,GoFiles", "-tags", test.tags, mainPackage)
				list.Dir = repoRoot(t)
				list.Env = append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=1")
				output, err := list.Output()
				require.NoError(t, err)
				var packages, files []string
				for decoder := json.NewDecoder(strings.NewReader(string(output))); ; {
					var listed struct {
						ImportPath string
						GoFiles    []string
					}
					if err := decoder.Decode(&listed); errors.Is(err, io.EOF) {
						break
					} else {
						require.NoError(t, err)
					}
					packages = append(packages, listed.ImportPath)
					files = append(files, listed.GoFiles...)
				}
				require.Contains(t, packages, "manifold/cmd/manifold-desktop")
				assert.Equal(t, test.want, slices.Contains(packages, adapter))
				assert.Equal(t, test.want, slices.Contains(files, "identity_desktoptest.go"))
				assert.NotContains(t, packages, "manifold/tests/desktop")
			})
		}
	}
}

// TestReleaseArtifactExcludesTestSupport inspects the compiled app, because
// the package list says nothing about how a given artifact was really built.
func TestReleaseArtifactExcludesTestSupport(t *testing.T) {
	path := os.Getenv(releaseAppEnv)
	if path == "" {
		t.Skipf("set %s to the release executable", releaseAppEnv)
	}
	require.NoError(t, checkRelease(path))
}

func TestCheckReleaseFindsTestSupport(t *testing.T) {
	// This test binary links the adapter, so it must be rejected.
	executable, err := os.Executable()
	require.NoError(t, err)
	require.ErrorContains(t, checkRelease(executable), "MANIFOLD_TEST_SCENARIO")
	require.Error(t, checkRelease(filepath.Join(t.TempDir(), "missing")))
}
