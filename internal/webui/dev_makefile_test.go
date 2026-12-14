package webui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func makeDryRun(t *testing.T, root string, target string) string {
	t.Helper()

	cmd := exec.Command("make", "-n", "--no-print-directory", target)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make -n %s failed: %v\n%s", target, err, out)
	}
	return string(out)
}

func repoRoot(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "Makefile")); err == nil {
			return dir
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("repo root with Makefile not found")
		}
		dir = parent
	}
}

func TestDevBuildsTheDesktopHost(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "Makefile"))
	require.NoError(t, err)
	require.NotRegexp(t, `(?m)^dev(?:-frontend|-backend)?:`, string(raw))
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make unavailable")
	}
	output := makeDryRun(t, root, "dev-desktop")
	require.Contains(t, output, "./cmd/manifold-desktop")
	require.Contains(t, output, "run build")
	require.NotContains(t, output, "./cmd/agentd")
}
