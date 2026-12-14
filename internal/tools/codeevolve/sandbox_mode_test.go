package codeevolve

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"manifold/internal/config"
	"manifold/internal/llm"

	"github.com/stretchr/testify/require"
)

type outsideFileProvider struct{ prompt string }

func (p *outsideFileProvider) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	p.prompt = msgs[0].Content
	return llm.Message{}, errors.New("provider fixture reached")
}
func (p *outsideFileProvider) ChatStream(context.Context, []llm.Message, []llm.ToolSchema, string, llm.StreamHandler) error {
	return nil
}

func TestCodeEvolveReadsOutsideFileInOffMode(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	target := filepath.Join(t.TempDir(), "outside.py")
	require.NoError(t, os.WriteFile(target, []byte("# outside-fixture-marker\n# EVOLVE-BLOCK-START\nprint(1)\n# EVOLVE-BLOCK-END\n"), 0600))
	provider := &outsideFileProvider{}
	cfg := &config.Config{Workdir: base}
	cfg.Exec.Sandbox.Mode = config.SandboxModeOff
	tool := New(cfg, provider)
	raw, err := json.Marshal(callArgs{FilePath: target, Generations: 1})
	require.NoError(t, err)
	result, err := tool.Call(context.Background(), raw)
	require.NoError(t, err)
	require.Contains(t, result.(callResult).Error, "provider fixture reached")
	require.Contains(t, provider.prompt, "outside-fixture-marker")
	cfg.Exec.Sandbox.Mode = config.SandboxModePermissive
	result, err = tool.Call(context.Background(), raw)
	require.NoError(t, err)
	require.Contains(t, result.(callResult).Error, "absolute paths not allowed")
}
