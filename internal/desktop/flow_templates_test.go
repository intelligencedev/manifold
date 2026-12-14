package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/warpp"

	"github.com/stretchr/testify/require"
)

const workflowFixture = `{"version":1,"document":{"id":"old","name":"private-title","description":"private-instructions","project_id":"private-work","publish":{"tool":true},"inputs":[{"name":"query","type":"text","default":"private-default"}],"nodes":[{"id":"first","type":"data.stringify","inputs":{"value":{"from":"input.query"},"token":{"value":"private-key"}}},{"id":"second","type":"control.map","inputs":{"values":[{"from":"first.text"},{"value":"private-2"}],"args":{"key":{"value":"private-3"},"other":{"from":"first.text"}}},"body":{"nodes":[{"id":"inner","type":"llm.generate","inputs":{"key":{"value":"private-4"}}}],"outputs":{"text":{"from":"inner.text"}}}}],"outputs":{"out":{"from":"second.text"}}},"canvas":{"nodes":{"first":{"x":12,"y":30,"label":"private-name"}},"notes":[{"note":"private-note"}]}}`

func TestFlowTemplateRoundTrip(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "template.json")
	choose := func() (string, error) { return path, nil }
	files := NewFlowTemplates(nil)
	files.open, files.save = choose, choose
	saved, err := files.Export(t.Context(), workflowFixture)
	require.NoError(t, err)
	require.True(t, saved)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotContains(t, string(data), "private")
	require.NotContains(t, string(data), "old")
	_, err = files.Export(t.Context(), workflowFixture)
	require.Error(t, err)
	for _, source := range []string{string(data), workflowFixture} {
		require.NoError(t, os.WriteFile(path, []byte(source), 0600))
		draft, err := files.Import(t.Context())
		require.NoError(t, err)
		require.NotContains(t, draft, "private")
		var result struct {
			Document warpp.Document `json:"document"`
			Canvas   warpp.Canvas   `json:"canvas"`
		}
		require.NoError(t, json.Unmarshal([]byte(draft), &result))
		require.NotEmpty(t, result.Document.ID)
		require.NotEqual(t, "old", result.Document.ID)
		require.False(t, result.Document.Publish.Tool)
		require.Empty(t, result.Document.ProjectID)
		require.Equal(t, float64(12), result.Canvas.Nodes["first"].X)
		require.Equal(t, "input.query", result.Document.Nodes[0].Inputs["value"].One.From)
		require.Len(t, result.Document.Nodes[1].Inputs["values"].List, 1)
		require.Len(t, result.Document.Nodes[1].Inputs["args"].Named, 1)
		require.Empty(t, result.Document.Nodes[1].Body.Nodes[0].Inputs)
	}
}

func TestFlowTemplateFailures(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "private-name.json")
	choose := func() (string, error) { return path, nil }
	files := NewFlowTemplates(nil)
	files.open, files.save = choose, choose
	for _, bad := range []string{"{}", workflowFixture + "{}", strings.Replace(workflowFixture, "\"version\":1", "\"version\":2", 1), strings.Replace(workflowFixture, "\"first\"", "\"__proto__\"", 1), strings.Repeat("a", (1<<20)+1)} {
		require.NoError(t, os.WriteFile(path, []byte(bad), 0600))
		result, err := files.Import(t.Context())
		require.Empty(t, result)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := files.Import(ctx)
	require.ErrorIs(t, err, context.Canceled)
	_, err = files.Export(ctx, workflowFixture)
	require.ErrorIs(t, err, context.Canceled)
	path = ""
	raw, err := files.Import(t.Context())
	require.NoError(t, err)
	require.Empty(t, raw)
	saved, err := files.Export(t.Context(), workflowFixture)
	require.NoError(t, err)
	require.False(t, saved)
}
