package retrieve

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"

	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"

	"github.com/stretchr/testify/require"
)

func TestParallelCandidates_Memory(t *testing.T) {
	ctx := context.Background()
	search := databases.NewMemorySearch()
	vector := databases.NewMemoryVector()

	// Seed a tiny corpus: one doc with two chunks
	_ = search.Index(ctx, "doc:acme:alpha", "alpha beta gamma", map[string]string{"tenant": "acme", "lang": "english", "type": "doc"})
	_ = search.Index(ctx, "chunk:doc:acme:alpha:0", "alpha section details", map[string]string{"tenant": "acme", "lang": "english", "type": "chunk", "doc_id": "doc:acme:alpha"})
	_ = search.Index(ctx, "chunk:doc:acme:alpha:1", "beta appendix info", map[string]string{"tenant": "acme", "lang": "english", "type": "chunk", "doc_id": "doc:acme:alpha"})

	// Seed vectors for the two chunks; use small made-up vectors
	_ = vector.Upsert(ctx, "chunk:doc:acme:alpha:0", []float32{1, 0}, map[string]string{"tenant": "acme", "doc_id": "doc:acme:alpha", "type": "chunk"})
	_ = vector.Upsert(ctx, "chunk:doc:acme:alpha:1", []float32{0, 1}, map[string]string{"tenant": "acme", "doc_id": "doc:acme:alpha", "type": "chunk"})

	plan := QueryPlan{Query: "alpha", Lang: "english", FtK: 2, VecK: 2, Filters: map[string]string{"tenant": "acme"}}
	// Query vector close to first chunk
	qvec := []float32{1, 0}
	fts, vrs, diag, err := ParallelCandidates(ctx, search, vector, plan, qvec)
	if err != nil {
		t.Fatalf("ParallelCandidates error: %v", err)
	}
	if len(fts) == 0 {
		t.Fatalf("expected non-empty FTS candidates")
	}
	if len(vrs) == 0 {
		t.Fatalf("expected non-empty vector candidates")
	}
	if diag.FtLatency == 0 && diag.VecLatency == 0 {
		t.Fatalf("expected some latency recorded")
	}
}

func TestParallelCandidates_SQLiteFallsBackToDocumentsForChunkAwareSearch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := sqlitep.Open(ctx, sqlitep.Config{
		Path:          filepath.Join(t.TempDir(), "manifold.db"),
		BusyTimeoutMs: 10000,
		WAL:           true,
		MaxOpenConns:  1,
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	search := databases.NewSQLiteSearch(db)

	if err := search.Index(ctx, "doc:web:rare", "rare fetch keyword appears in this fetched page", map[string]string{"source": "web_fetch"}); err != nil {
		t.Fatalf("Index() error = %v", err)
	}

	plan := QueryPlan{
		Query:   "rare_fetch-key",
		Lang:    "english",
		FtK:     5,
		Filters: map[string]string{"lang": "english"},
	}
	fts, _, diag, err := ParallelCandidates(ctx, search, nil, plan, nil)
	if err != nil {
		t.Fatalf("ParallelCandidates error: %v", err)
	}
	if len(fts) != 1 || fts[0].ID != "doc:web:rare" {
		t.Fatalf("unexpected FTS candidates: %#v", fts)
	}
	if diag.FtCount != 1 {
		t.Fatalf("expected one FTS diagnostic count, got %+v", diag)
	}
}

type fallbackSearch struct{ databases.FullTextSearch }
type unfilteredVector struct{ databases.VectorStore }

func (v unfilteredVector) SimilaritySearch(ctx context.Context, vec []float32, k int, _ map[string]string) ([]databases.VectorResult, error) {
	return v.VectorStore.SimilaritySearch(ctx, vec, k, nil)
}
func TestScopedSearchFiltersUnscopedAdapters(t *testing.T) {
	ctx := t.Context()
	search := fallbackSearch{databases.NewMemorySearch()}
	vector := unfilteredVector{databases.NewMemoryVector()}
	for _, id := range []string{"other", "this", "unscoped"} {
		meta := map[string]string{}
		if id != "unscoped" {
			meta["project_id"] = id
		}
		require.NoError(t, search.Index(ctx, id, "matching text", meta))
		require.NoError(t, vector.Upsert(ctx, id, []float32{1, 0}, meta))
	}
	plan := QueryPlan{Query: "matching", FtK: 10, VecK: 10, Filters: map[string]string{"project_id": "this"}}
	texts, vectors, diag, err := ParallelCandidates(ctx, search, vector, plan, []float32{1, 0})
	require.NoError(t, err)
	require.Equal(t, 1, diag.FtCount)
	require.Equal(t, 1, diag.VecCount)
	require.Equal(t, "this", texts[0].ID)
	require.Equal(t, "this", vectors[0].ID)
}

func TestQueryPlanRetainsScopeAtFilterLimit(t *testing.T) {
	f := map[string]string{"project_id": "one", "tenant": "owner"}
	for i := range maxFilterEntries * 2 {
		f[strconv.Itoa(i)] = "v"
	}
	plan := BuildQueryPlan(t.Context(), "example", RetrieveOptions{Filter: f})
	require.False(t, plan.InScope(nil))
	require.False(t, plan.InScope(map[string]string{"tenant": "owner", "project_id": "other"}))
	require.True(t, plan.InScope(map[string]string{"tenant": "owner", "project_id": "one"}))
}
