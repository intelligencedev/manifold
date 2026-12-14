package desktop

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// releaseAppEnv names an installed or packaged release executable to inspect.
const releaseAppEnv = "MANIFOLD_DESKTOP_APP"

// releaseStartEnv allows launching that executable.
const releaseStartEnv = "MANIFOLD_DESKTOP_START"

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

// TestReleaseArtifact inspects the compiled app, because the package list says
// nothing about how a given artifact was really built. It needs the UI build
// the artifact was made from in internal/webui/dist.
func TestReleaseArtifact(t *testing.T) {
	path := os.Getenv(releaseAppEnv)
	if path == "" {
		t.Skipf("set %s to the release executable", releaseAppEnv)
	}
	repo := repoRoot(t)
	require.NoError(t, checkRelease(path))
	binary, err := os.ReadFile(path)
	require.NoError(t, err)
	files, err := shippedFiles(repo)
	require.NoError(t, err)
	assert.NoError(t, checkContents(binary, files))
	assert.NoError(t, checkBundle(repo, path))
}

// TestReleaseArtifactStarts launches the release app on an empty temporary
// home. Run it only where no other Manifold is running: a second launch hands
// over to the first, which would be the user's own app.
func TestReleaseArtifactStarts(t *testing.T) {
	path := os.Getenv(releaseAppEnv)
	if path == "" || os.Getenv(releaseStartEnv) == "" {
		t.Skipf("set %s to the release executable and %s=1", releaseAppEnv, releaseStartEnv)
	}
	require.NoError(t, startsCleanly(exec.Command(path), t.TempDir(), 2*time.Minute))
}

func TestReleaseProfileIsIsolated(t *testing.T) {
	executable, err := os.Executable()
	require.NoError(t, err)
	t.Setenv("MANIFOLD_DESKTOP_APP", "do-not-inherit")
	t.Setenv("OPENAI_API_KEY", "synthetic")
	require.NoError(t, startsCleanly(exec.Command(executable, "release", "isolated"), t.TempDir(), 5*time.Second))
}

func TestStartsCleanly(t *testing.T) {
	t.Parallel()
	executable, err := os.Executable()
	require.NoError(t, err)
	tests := []struct {
		mode string
		want string
	}{
		{"ready", ""},
		{"exits", "exited during startup"},
		{"starting", "did not become ready"},
		{"no-skills", "did not become ready"},
		{"unowned", "does not own its profile"},
	}
	for _, test := range tests {
		t.Run(test.mode, func(t *testing.T) {
			t.Parallel()
			err := startsCleanly(exec.Command(executable, "release", test.mode), t.TempDir(), 3*time.Second)
			if test.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, test.want)
		})
	}
}

func TestCheckContents(t *testing.T) {
	t.Parallel()
	files := map[string][]byte{"page": []byte("<html>real</html>"), "script": []byte("console.log(1)")}
	shipped := []byte("....<html>real</html>..console.log(1)..")

	require.NoError(t, checkContents(shipped, files))
	assert.ErrorContains(t, checkContents([]byte("....<html>real</html>.."), files), "script is missing or stale")
	assert.ErrorContains(t, checkContents(append(shipped, placeholderTitle...), files), "placeholder")
	assert.ErrorContains(t, checkContents(shipped, map[string][]byte{"page": nil}), "page is empty")
}

func TestCheckBundle(t *testing.T) {
	t.Parallel()
	repo := repoRoot(t)
	contents := filepath.Join(t.TempDir(), "Manifold.app", "Contents")
	executable := filepath.Join(contents, "MacOS", "Manifold")
	require.NoError(t, os.MkdirAll(filepath.Join(contents, "Resources"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(contents, "Info.plist"), infoPlist(), 0o600))
	archive := func(names ...string) {
		file, err := os.Create(filepath.Join(contents, "Resources", "Manifold-for-Chrome.zip"))
		require.NoError(t, err)
		writer := zip.NewWriter(file)
		for _, name := range names {
			content, err := chromeFile(repo, name)
			require.NoError(t, err)
			entry, err := writer.Create(name)
			require.NoError(t, err)
			_, err = entry.Write(content)
			require.NoError(t, err)
		}
		require.NoError(t, writer.Close())
		require.NoError(t, file.Close())
	}

	require.NoError(t, checkBundle(repo, filepath.Join(t.TempDir(), "Manifold.exe")), "not a bundle")
	require.ErrorContains(t, checkBundle(repo, executable), "Chrome extension archive")
	archive(chromeFiles[:2]...)
	require.ErrorContains(t, checkBundle(repo, executable), "worker.js is missing or stale")
	archive(chromeFiles...)
	err := checkBundle(repo, executable)
	require.ErrorContains(t, err, "Info.plist does not start Manifold")
	assert.NotContains(t, err.Error(), "Chrome")
}

func TestCheckReleaseFindsTestSupport(t *testing.T) {
	// This test binary links the adapter, so it must be rejected.
	executable, err := os.Executable()
	require.NoError(t, err)
	require.ErrorContains(t, checkRelease(executable), "MANIFOLD_TEST_SCENARIO")
	require.Error(t, checkRelease(filepath.Join(t.TempDir(), "missing")))
}
