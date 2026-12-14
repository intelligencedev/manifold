package databases

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A row that exists only in the full-text tables shows whether an operation
// kept the index or rebuilt it from the base tables.
func TestSQLiteSearchKeepsItsIndex(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openTestSQLite(t)
	store := NewSQLiteSearch(db).(*sqliteSearch)
	require.NoError(t, store.Index(ctx, "doc", "the lighthouse keeper", nil))
	require.NoError(t, store.UpsertChunk(ctx, ChunkSearchRow{ID: "chunk:1", DocID: "doc", Text: "the lighthouse lamp"}))
	_, err := db.ExecContext(ctx, `INSERT INTO manifold_documents_fts(id, text, metadata) VALUES('marker', 'zebra', '{}')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO manifold_chunks_fts(id, doc_id, text, metadata, lang) VALUES('chunk:marker', 'marker', 'zebra', '{}', '')`)
	require.NoError(t, err)

	operations := map[string]func() error{
		"search": func() error { _, err := store.Search(ctx, "lighthouse", 5); return err },
		"chunks": func() error { _, err := store.SearchChunks(ctx, "lighthouse", "", 5, nil); return err },
		"lookup": func() error { _, _, err := store.GetByID(ctx, "doc"); return err },
		"index":  func() error { return store.Index(ctx, "other", "harbour", nil) },
		"remove": func() error { return store.Remove(ctx, "other") },
		"reopen": func() error { return NewSQLiteSearch(db).(*sqliteSearch).Init(ctx) },
	}
	for name, run := range operations {
		require.NoError(t, run(), name)
		for _, table := range []string{"manifold_documents_fts", "manifold_chunks_fts"} {
			var found int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE `+table+` MATCH 'zebra'`).Scan(&found))
			require.Equal(t, 1, found, "%s rebuilt %s", name, table)
		}
	}
}

func TestSQLiteSearchUpgradesTheOldTokenizer(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openTestSQLite(t)
	_, err := db.ExecContext(ctx, `
CREATE TABLE manifold_documents (id TEXT PRIMARY KEY, text TEXT NOT NULL, metadata TEXT NOT NULL DEFAULT '{}');
CREATE VIRTUAL TABLE manifold_documents_fts USING fts5(id UNINDEXED, text, metadata UNINDEXED, tokenize='unicode61');
INSERT INTO manifold_documents VALUES('doc', 'the ships were sailing', '{"kind":"note"}');
INSERT INTO manifold_documents_fts VALUES('doc', 'the ships were sailing', '{"kind":"note"}');
CREATE TABLE manifold_chunks (id TEXT PRIMARY KEY, doc_id TEXT NOT NULL, idx INTEGER NOT NULL, text TEXT NOT NULL, metadata TEXT NOT NULL DEFAULT '{}', lang TEXT NOT NULL DEFAULT '');
CREATE VIRTUAL TABLE manifold_chunks_fts USING fts5(id UNINDEXED, doc_id UNINDEXED, text, metadata UNINDEXED, lang UNINDEXED);
INSERT INTO manifold_chunks VALUES('chunk:1', 'doc', 0, 'sailing at dawn', '{}', 'en');
INSERT INTO manifold_chunks_fts VALUES('chunk:1', 'doc', 'sailing at dawn', '{}', 'en');
`)
	require.NoError(t, err)

	store := NewSQLiteSearch(db).(*sqliteSearch)
	hits, err := store.Search(ctx, "sails", 5)
	require.NoError(t, err)
	require.Len(t, hits, 1, "stemming finds the older document")
	require.Equal(t, map[string]string{"kind": "note"}, hits[0].Metadata)
	chunks, err := store.SearchChunks(ctx, "sails", "", 5, nil)
	require.NoError(t, err)
	require.Len(t, chunks, 1)
	require.Equal(t, "chunk:1", chunks[0].ID)
}
