package agentd

import (
	"manifold/internal/config"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMemoryPatchBudget(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	path := filepath.Join(dir, "config.yaml")
	original := []byte("workdir: .\nmemory:\n  enabled: true\n  retrieval:\n    includeRecent: false\n")
	require.NoError(t, os.WriteFile(path, original, 0600))
	patch := func(fields any) error {
		_, err := persistConfigPatch(map[string]any{"memory": map[string]any{"retrieval": fields}})
		return err
	}
	for _, v := range []any{0, -1, 1.5, "1", nil} {
		for _, name := range []string{"maxTokensPerPrompt", "timeoutMs"} {
			require.Error(t, patch(map[string]any{name: v}))
			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, original, raw)
		}
	}
	require.NoError(t, patch(map[string]any{"maxTokensPerPrompt": 20, "timeoutMs": 500, "includeRecent": false}))
	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, 20, cfg.Memory.Retrieval.MaxTokensPerPrompt)
	require.Equal(t, 500, cfg.Memory.Retrieval.TimeoutMs)
	require.False(t, cfg.Memory.Retrieval.IncludeRecent)
}
