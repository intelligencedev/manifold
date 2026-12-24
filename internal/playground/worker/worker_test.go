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

func (variantRunner) RunTask(_ context.Context, task Task, _ Prompt) (provider.Response, error) {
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

func TestRenderPromptKeepsEveryInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		template string
		inputs   map[string]any
		want     Prompt
	}{
		{"placed by template", "Say hi to {{name}}", map[string]any{"name": "Ada"}, Prompt{User: "Say hi to Ada"}},
		{"system prompt only", "Greet the customer.", map[string]any{"question": "I am Ada."}, Prompt{System: "Greet the customer.", User: "I am Ada."}},
		{"partly placed", "Be {{tone}}.", map[string]any{"tone": "brief", "question": "Why?"}, Prompt{System: "Be brief.", User: "Why?"}},
		{"several unplaced", "Answer.", map[string]any{"b": []any{1, 2}, "a": "x"}, Prompt{System: "Answer.", User: "a: x\nb: [1,2]"}},
		{"empty template", " ", map[string]any{"q": "Why?"}, Prompt{User: "Why?"}},
		{"no inputs", "Hello", nil, Prompt{User: "Hello"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := renderPrompt(tt.template, tt.inputs)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestPromptStringJoinsParts(t *testing.T) {
	t.Parallel()

	require.Equal(t, "user", Prompt{User: "user"}.String())
	require.Equal(t, "system\n\nuser", Prompt{System: "system", User: "user"}.String())
}

type requestProvider struct{ got *provider.Request }

func (requestProvider) Name() string { return "request" }

func (p requestProvider) Complete(_ context.Context, req provider.Request) (provider.Response, error) {
	*p.got = req
	return provider.Response{}, nil
}

func TestProviderRunnerSendsSystemAndUser(t *testing.T) {
	t.Parallel()

	var got provider.Request
	_, err := NewProviderRunner(requestProvider{&got}).RunTask(t.Context(), Task{}, Prompt{System: "system", User: "user"})
	require.NoError(t, err)
	require.Equal(t, "system", got.System)
	require.Equal(t, "user", got.Prompt)
}

func TestFailedResultKeepsWhatWasAsked(t *testing.T) {
	t.Parallel()

	task := Task{RunID: "run", PromptTemplate: "Hi {{name}}", Row: dataset.Row{ID: "row", Inputs: map[string]any{"name": "Ada"}, Expected: "x"}}
	res := FailedResult(task, io.ErrShortWrite)
	require.NotEmpty(t, res.ID)
	require.Equal(t, "row", res.RowID)
	require.Equal(t, "Hi Ada", res.RenderedPrompt)
	require.Equal(t, "x", res.Expected)
	require.Equal(t, io.ErrShortWrite.Error(), res.Error)
}
