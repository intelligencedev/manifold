package worker

import (
	"context"
	"io"
	"os"
	"testing"

	"manifold/internal/playground/artifacts"
	"manifold/internal/playground/dataset"
	"manifold/internal/playground/provider"

	"github.com/stretchr/testify/require"
)

func TestRenderTemplateReplacesPlaceholders(t *testing.T) {
	t.Parallel()

	rendered, err := renderTemplate("Hello {{name}}", map[string]any{"name": "Ada"})
	require.NoError(t, err)
	require.Equal(t, "Hello Ada", rendered)
}

func TestRenderTemplateDetectsMissingPlaceholder(t *testing.T) {
	t.Parallel()

	rendered, err := renderTemplate("Hello {{name}} {{missing}}", map[string]any{"name": "Ada"})
	require.Error(t, err)
	require.Empty(t, rendered)
}

type variantRunner struct{}

func (variantRunner) RunTask(_ context.Context, task Task, _ string) (provider.Response, error) {
	return provider.Response{Output: task.Variant.ID}, nil
}

type brokenArtifacts struct{}

func (brokenArtifacts) Save(context.Context, string, artifacts.Artifact) (string, error) {
	return "", io.ErrShortWrite
}
func TestTaskArtifactsStayDistinct(t *testing.T) {
	w := NewWorkerWithRunner(variantRunner{}, artifacts.NewFilesystemStore(t.TempDir()))
	task := Task{RunID: "run", ShardID: "shard", Row: dataset.Row{ID: "same"}}
	paths := map[string]string{}
	for _, id := range []string{"one", "two"} {
		task.Variant.ID = id
		result, err := w.ExecuteTask(t.Context(), task)
		require.NoError(t, err)
		require.Len(t, result.Artifacts, 1)
		for _, path := range result.Artifacts {
			paths[id] = path
		}
	}
	require.NotEqual(t, paths["one"], paths["two"])
	for id, path := range paths {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, id, string(data))
	}
}
func TestTaskPropagatesArtifactFailure(t *testing.T) {
	_, err := NewWorkerWithRunner(variantRunner{}, brokenArtifacts{}).ExecuteTask(t.Context(), Task{})
	require.ErrorIs(t, err, io.ErrShortWrite)
}
