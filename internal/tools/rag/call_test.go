package ragtool

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/graphscope"
	"manifold/internal/persistence/databases"
)

func TestIngestedDocumentIsRetrieved(t *testing.T) {
	t.Parallel()
	manager := databases.Manager{Search: databases.NewMemorySearch(), Vector: databases.NewMemoryVector(), Graph: databases.NewMemoryGraph()}
	ingest, retrieve := NewIngestTool(manager), NewRetrieveTool(manager)
	call := func(ctx context.Context, tool interface {
		Call(context.Context, json.RawMessage) (any, error)
	}, args string) map[string]any {
		t.Helper()
		result, err := tool.Call(ctx, json.RawMessage(args))
		require.NoError(t, err)
		return result.(map[string]any)
	}
	first := call(t.Context(), ingest, `{"id":"doc:n:a","title":"Guide","text":"the lighthouse keeper","tenant":"t1"}`)
	require.Equal(t, true, first["ok"], first)
	require.NotEmpty(t, first["chunk_ids"])
	versioned := call(t.Context(), ingest, `{"id":"doc:n:a","title":"Guide","text":"the lighthouse keeper left","tenant":"t1","options":{"reingest_policy":"overwrite"}}`)
	require.Equal(t, true, versioned["ok"], versioned)

	found := call(t.Context(), retrieve, `{"query":"lighthouse","k":3,"include_text":true,"tenant":"t1"}`)
	require.Equal(t, true, found["ok"], found)
	payload, err := json.Marshal(found["items"])
	require.NoError(t, err)
	require.Contains(t, string(payload), "keeper left")
	missed := call(t.Context(), retrieve, `{"query":"lighthouse","k":3,"include_text":true,"tenant":"t2"}`)
	payload, err = json.Marshal(missed["items"])
	require.NoError(t, err)
	require.NotContains(t, string(payload), "keeper", "another tenant finds nothing")

	refused := call(t.Context(), ingest, `{"id":" ","text":"no id"}`)
	require.Equal(t, false, refused["ok"])
	require.Equal(t, "document id is required", refused["error"])
}

// A chat's graph memory belongs to its own project or session whatever tenant
// the model writes into the arguments.
func TestChatGraphMemoryIgnoresTheRequestedTenant(t *testing.T) {
	t.Parallel()
	manager := databases.Manager{Search: databases.NewMemorySearch(), Vector: databases.NewMemoryVector(), Graph: databases.NewMemoryGraph()}
	ingest, retrieve := NewIngestTool(manager), NewRetrieveTool(manager)
	unscoped := graphscope.WithTenant(t.Context(), "")
	_, err := ingest.Call(unscoped, json.RawMessage(`{"id":"a","text":"x","options":{"magma":{"enabled":true}}}`))
	require.ErrorContains(t, err, "requires a project or session")
	for _, args := range []string{`{"query":"x","graph_augment":true}`, `{"query":"x","magma":{"enabled":true}}`, `{"query":"x","tenant":"chat:1:project:aa"}`} {
		_, err = retrieve.Call(unscoped, json.RawMessage(args))
		require.ErrorContains(t, err, "requires a project or session", args)
	}

	mine, theirs := graphscope.Tenant(1, "p", ""), graphscope.Tenant(2, "p", "")
	_, err = ingest.Call(graphscope.WithTenant(t.Context(), mine), json.RawMessage(`{"id":"doc:n:a","text":"lighthouse secret","tenant":"`+mine+`"}`))
	require.NoError(t, err)
	result, err := retrieve.Call(graphscope.WithTenant(t.Context(), theirs), json.RawMessage(`{"query":"lighthouse","include_text":true,"tenant":"`+mine+`"}`))
	require.NoError(t, err)
	payload, err := json.Marshal(result.(map[string]any)["items"])
	require.NoError(t, err)
	require.NotContains(t, string(payload), "secret")
}
