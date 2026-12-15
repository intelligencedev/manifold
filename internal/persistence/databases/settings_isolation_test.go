package databases

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/observability"
	"manifold/internal/persistence"
)

func TestSpecialistReadIsolation(t *testing.T) {
	ctx := t.Context()
	db := openTestSQLite(t)
	for name, store := range map[string]persistence.SpecialistsStore{
		"memory": NewMemorySpecialistsStore(),
		"sqlite": NewSQLiteSpecialistsStoreWithCodec(db, testDatabaseSecretsCodec(t)),
	} {
		t.Run(name, func(t *testing.T) {
			original := persistence.Specialist{
				Name: "example", Provider: "openai", APIKey: "test-key",
				AllowTools: []string{"list"}, AutoDiscover: new(false),
				ExtraHeaders: map[string]string{"Authorization": "test-header"},
				ExtraParams:  map[string]any{"nested": []any{"original"}, "password": "test-value"},
				Harness:      &persistence.SpecialistHarness{TerminalTools: []string{"list"}},
			}
			saved, err := store.Upsert(ctx, 0, original)
			require.NoError(t, err)
			original.AllowTools[0] = "changed"
			saved.ExtraHeaders["Authorization"] = "changed"
			saved.ExtraParams["nested"].([]any)[0] = "changed"
			records, err := store.List(ctx, 0)
			require.NoError(t, err)
			require.Len(t, records, 1)
			records[0].Harness.TerminalTools[0] = "changed"
			*records[0].AutoDiscover = true
			all, err := store.ListForDisplay(ctx, 0)
			require.NoError(t, err)
			require.Len(t, all, 1)
			entry, ok, err := store.GetForDisplay(ctx, 0, original.Name)
			require.NoError(t, err)
			require.True(t, ok)
			for _, v := range []persistence.Specialist{all[0], entry} {
				require.Equal(t, observability.RedactedValue, v.APIKey)
				require.NotEqual(t, "test-header", v.ExtraHeaders["Authorization"])
				require.Equal(t, observability.RedactedValue, v.ExtraParams["password"])
			}
			entry.AllowTools[0] = "modified"
			require.NoError(t, store.Delete(ctx, 5, original.Name))
			got, ok, err := store.GetByName(ctx, 0, original.Name)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, []string{"list"}, got.AllowTools)
			require.Equal(t, []string{"list"}, got.Harness.TerminalTools)
			require.False(t, *got.AutoDiscover)
			require.Equal(t, "test-header", got.ExtraHeaders["Authorization"])
			require.Equal(t, []any{"original"}, got.ExtraParams["nested"])
			require.Equal(t, "test-value", got.ExtraParams["password"])
			require.NoError(t, store.Delete(ctx, 0, original.Name))
			_, ok, err = store.GetForDisplay(ctx, 0, original.Name)
			require.NoError(t, err)
			require.False(t, ok)
		})
	}
}

func TestSQLiteMCPDeleteIsScoped(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openTestSQLite(t)
	store := NewSQLiteMCPStoreWithCodec(db, testDatabaseSecretsCodec(t))
	for _, uid := range []int64{0, 7} {
		_, err := store.Upsert(ctx, uid, persistence.MCPServer{Name: "one", URL: "https://fixture.invalid", BearerToken: "synthetic"})
		require.NoError(t, err)
	}
	require.NoError(t, store.Delete(ctx, 0, "one"))
	require.NoError(t, store.Delete(ctx, 0, "one"))
	_, ok, err := store.GetByName(ctx, 0, "one")
	require.NoError(t, err)
	require.False(t, ok)
	kept, ok, err := store.GetByName(ctx, 7, "one")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "synthetic", kept.BearerToken)
}

// Production supplies an app codec explicitly. The convenience constructors
// must never silently replace missing key material before a deletion.
func TestUnkeyedStoresRefuseDeletion(t *testing.T) {
	t.Setenv("MANIFOLD_SECRETS_KEY", "")
	db := openTestSQLite(t)
	ctx := t.Context()
	require.Error(t, NewSQLiteMCPStore(db).Delete(ctx, 0, "remote"))
	require.Error(t, NewSQLiteSpecialistsStore(db).Delete(ctx, 0, "worker"))
}
