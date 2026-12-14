package specialists

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
	"manifold/internal/tools/filetool"

	"github.com/stretchr/testify/require"
)

type sandboxFileProvider struct {
	args   json.RawMessage
	calls  int
	result string
}

func (p *sandboxFileProvider) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	p.calls++
	if p.calls == 1 {
		return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "read", Name: "file_read", Args: p.args}}}, nil
	}
	p.result = msgs[len(msgs)-1].Content
	return llm.Message{Role: "assistant", Content: "done"}, nil
}
func (p *sandboxFileProvider) ChatStream(context.Context, []llm.Message, []llm.ToolSchema, string, llm.StreamHandler) error {
	return nil
}

func TestRegistrySandboxModeReachesDirectSpecialistTools(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	target := filepath.Join(t.TempDir(), "outside")
	require.NoError(t, os.WriteFile(target, []byte("outside-specialist-fixture"), 0600))
	reg := tools.NewRegistry()
	reg.Register(filetool.NewReadTool([]string{base}, 0))
	registry := NewRegistry(config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "fixture", Model: "fixture"}}, []config.SpecialistConfig{{Name: "reader", EnableTools: true, AllowTools: []string{"file_read"}}}, http.DefaultClient, reg)
	registry.SetWorkdir(base)
	for _, mode := range []config.SandboxMode{config.SandboxModePermissive, config.SandboxModeOff} {
		registry.SetSandboxMode(mode)
		a, ok := registry.Get("reader")
		require.True(t, ok)
		args, err := json.Marshal(map[string]string{"path": target})
		require.NoError(t, err)
		provider := &sandboxFileProvider{args: args}
		a.provider = provider
		_, err = a.Inference(sandbox.WithBaseDir(context.Background(), base), "read", nil)
		require.NoError(t, err)
		require.Equal(t, mode == config.SandboxModeOff, strings.Contains(provider.result, "outside-specialist-fixture"))
		require.Equal(t, mode == config.SandboxModeOff, strings.Contains(a.System, "path confinement is disabled"))
	}
}
