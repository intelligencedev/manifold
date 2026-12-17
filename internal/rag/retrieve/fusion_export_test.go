package retrieve

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/persistence/databases"
)

func TestFuseAndDiversifyRanksBothListsAndCaps(t *testing.T) {
	t.Parallel()
	fts := []databases.SearchResult{
		{ID: "chunk:doc-a:0", Snippet: "alpha", Text: "alpha text", Metadata: map[string]string{"doc_id": "doc-a"}},
		{ID: "chunk:doc-b:0", Snippet: "beta"},
	}
	vec := []databases.VectorResult{
		{ID: "chunk:doc-b:0", Score: 0.9},
		{ID: "chunk:doc-c:0", Score: 0.8},
	}
	items := FuseAndDiversify(fts, vec, QueryPlan{FtK: 2, VecK: 2}, RetrieveOptions{K: 10, UseRRF: true})
	require.Len(t, items, 3)
	// Found by both lists, so it outranks single-list hits.
	assert.Equal(t, "chunk:doc-b:0", items[0].ID)
	assert.Equal(t, "doc-b", items[0].DocID)
	for i := 1; i < len(items); i++ {
		assert.GreaterOrEqual(t, items[i-1].Score, items[i].Score)
	}
	byID := map[string]RetrievedItem{}
	for _, it := range items {
		byID[it.ID] = it
		assert.Equal(t, it.Score, it.Explanation["fused"])
	}
	assert.Equal(t, "alpha text", byID["chunk:doc-a:0"].Text)
	assert.Equal(t, "doc-c", byID["chunk:doc-c:0"].DocID)

	capped := FuseAndDiversify(fts, vec, QueryPlan{FtK: 2, VecK: 2}, RetrieveOptions{K: 1, UseRRF: true})
	require.Len(t, capped, 1)
	assert.Equal(t, items[0].ID, capped[0].ID)

	assert.Empty(t, FuseAndDiversify(nil, nil, QueryPlan{}, RetrieveOptions{}))
}

func TestFuseAndDiversifyDefaultsToTen(t *testing.T) {
	t.Parallel()
	var fts []databases.SearchResult
	for i := range 15 {
		fts = append(fts, databases.SearchResult{ID: fmt.Sprintf("chunk:doc-%02d:0", i)})
	}
	items := FuseAndDiversify(fts, nil, QueryPlan{FtK: 15}, RetrieveOptions{})
	assert.Len(t, items, 10)
}

func TestDeriveDocIDPublic(t *testing.T) {
	t.Parallel()
	tests := []struct {
		id   string
		md   map[string]string
		want string
	}{
		{"chunk:doc-1:4", nil, "doc-1"},
		{"chunk:ns:doc-1:4", nil, "ns:doc-1"},
		{"chunk:doc-1:4", map[string]string{"doc_id": "explicit"}, "explicit"},
		{"chunk:nocolon", nil, "chunk:nocolon"},
		{"plain-doc", nil, "plain-doc"},
		{"", map[string]string{"doc_id": ""}, ""},
	}
	for _, tc := range tests {
		assert.Equal(t, tc.want, DeriveDocIDPublic(tc.id, tc.md), tc.id)
	}
}
