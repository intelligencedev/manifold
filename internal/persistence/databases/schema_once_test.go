package databases

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemaOnceRetriesAfterFailure(t *testing.T) {
	t.Parallel()
	var o schemaOnce
	calls := 0
	boom := errors.New("boom")
	require.ErrorIs(t, o.Do(func() error { calls++; return boom }), boom)
	require.NoError(t, o.Do(func() error { calls++; return nil }))
	require.NoError(t, o.Do(func() error { calls++; return boom }))
	assert.Equal(t, 2, calls, "a successful setup runs once and is not repeated")
}

// A caller whose context is canceled must not leave the store unusable for
// every later caller.
func TestSQLiteStoresInitAfterCanceledFirstCall(t *testing.T) {
	t.Parallel()
	codec := testDatabaseSecretsCodec(t)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, init := range map[string]func(*testing.T) func(context.Context) error{
		"named secrets": func(t *testing.T) func(context.Context) error {
			return NewSQLiteNamedSecretsStoreWithCodec(openTestSQLite(t), codec).Init
		},
		"specialists": func(t *testing.T) func(context.Context) error {
			return NewSQLiteSpecialistsStoreWithCodec(openTestSQLite(t), codec).Init
		},
		"teams": func(t *testing.T) func(context.Context) error {
			return NewSQLiteSpecialistTeamsStore(openTestSQLite(t)).Init
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			initStore := init(t)
			require.ErrorIs(t, initStore(canceled), context.Canceled)
			require.NoError(t, initStore(context.Background()))
		})
	}
}
