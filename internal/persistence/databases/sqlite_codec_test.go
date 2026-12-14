package databases

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/secrets"
)

// Each request initializes its store before reading encrypted fields. Parallel
// requests must observe the same codec, including on first use.
func TestSQLiteConcurrentCodecInit(t *testing.T) {
	t.Parallel()
	db := openTestSQLite(t)
	codec := testDatabaseSecretsCodec(t)
	for name, init := range map[string]func(context.Context) error{
		"specialists": NewSQLiteSpecialistsStoreWithCodec(db, codec).Init,
		"mcp":         NewSQLiteMCPStoreWithCodec(db, codec).Init,
		"named":       NewSQLiteNamedSecretsStoreWithCodec(db, codec).Init,
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			const clients = 8
			start := make(chan struct{})
			results := make(chan error, clients)
			for range clients {
				go func() {
					<-start
					results <- init(ctx)
				}()
			}
			close(start)
			for range clients {
				if err := <-results; err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestSQLiteCodecRetriesUntilFirstSuccess(t *testing.T) {
	db := openTestSQLite(t)
	store := NewSQLiteNamedSecretsStore(db)
	t.Setenv(secrets.EnvKeyName, "")
	require.Error(t, store.Init(t.Context()))
	t.Setenv(secrets.EnvKeyName, testSecretsKey(t))
	require.NoError(t, store.Init(t.Context()))
	t.Setenv(secrets.EnvKeyName, "")
	require.NoError(t, store.Init(t.Context()))
}
