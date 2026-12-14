package codeqa

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	appcodeqa "manifold/internal/codeqa"
	codeqaservice "manifold/internal/codeqa/service"
	"manifold/internal/config"

	"github.com/stretchr/testify/require"
)

type outsideRepoRunner struct{ dir string }

func (r *outsideRepoRunner) LookPath(string) (string, error) { return "fixture", nil }
func (r *outsideRepoRunner) Run(_ context.Context, dir string, _ appcodeqa.CommandRequest) (appcodeqa.CommandResult, error) {
	r.dir = dir
	return appcodeqa.CommandResult{}, errors.New("outside repo fixture reached")
}
func TestCodeQAToolsAcceptOutsideRepositoryInOffMode(t *testing.T) {
	t.Parallel()
	base, outside := t.TempDir(), t.TempDir()
	cfg := &config.Config{Workdir: base}
	cfg.Exec.Sandbox.Mode = config.SandboxModeOff
	runner := &outsideRepoRunner{}
	svc := codeqaservice.New(appcodeqa.Options{Workdir: base, ArtifactDir: t.TempDir()}, runner, fakeProvider{}, nil)
	for _, tool := range []*Tool{NewJudge(cfg, svc), NewRun(cfg, svc), NewOptimize(cfg, svc)} {
		// Judge mode exercises repository resolution without creating worktrees.
		raw, err := json.Marshal(appcodeqa.RunRequest{Mode: appcodeqa.ModeJudge, RepositoryPath: outside})
		require.NoError(t, err)
		result, err := tool.Call(context.Background(), raw)
		require.NoError(t, err)
		require.Equal(t, outside, result.(appcodeqa.RunResult).Repository)
		require.Equal(t, outside, runner.dir)
	}
	cfg.Exec.Sandbox.Mode = config.SandboxModePermissive
	raw, _ := json.Marshal(appcodeqa.RunRequest{RepositoryPath: outside})
	_, err := NewJudge(cfg, svc).Call(context.Background(), raw)
	require.ErrorContains(t, err, "absolute paths not allowed")
}
