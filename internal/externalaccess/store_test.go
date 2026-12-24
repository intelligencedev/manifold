package externalaccess

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStoreTokenLifecycleAndGenerationBinding(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	storePath := filepath.Join(t.TempDir(), StoreFilename)
	store, err := OpenStore(ctx, storePath)
	require.NoError(t, err)
	defer store.Close()

	// Initial reconciliation records generation without enabling external access.
	disabled, err := store.ReconcileDBGeneration(ctx, "manifold.db")
	require.NoError(t, err)
	require.False(t, disabled)

	cfg, err := store.GetConfig(ctx)
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
	require.Equal(t, DefaultPort, cfg.Port)
	require.Equal(t, "manifold.db", cfg.ApprovedDBGeneration)

	// Enable external access for manifold.db.
	cfg, err = store.UpdateConfig(ctx, true, false, DefaultPort, "manifold.db")
	require.NoError(t, err)
	require.True(t, cfg.Enabled)
	require.False(t, cfg.Paused)

	// Issue an observer token and verify it.
	created, err := store.CreateToken(ctx, CreateTokenInput{
		Label:   "Claude Code",
		Preset:  PresetObserver,
		TTLDays: 30,
	})
	require.NoError(t, err)
	require.NotEmpty(t, created.Token)
	require.Equal(t, "Claude Code", created.Principal.Label)

	verified, err := store.VerifyToken(ctx, created.Token)
	require.NoError(t, err)
	require.Equal(t, created.Principal.ID, verified.Principal.ID)
	require.True(t, verified.Principal.Has(PermStatusRead))
	require.False(t, verified.Principal.Has(PermPricingWrite))

	// Invalid secret fails verification.
	_, err = store.VerifyToken(ctx, created.Token+"x")
	require.Error(t, err)

	// Pause immediately rejects active tokens.
	_, err = store.UpdateConfig(ctx, true, true, DefaultPort, "manifold.db")
	require.NoError(t, err)
	_, err = store.VerifyToken(ctx, created.Token)
	require.Error(t, err)

	// Unpause restores verification.
	_, err = store.UpdateConfig(ctx, true, false, DefaultPort, "manifold.db")
	require.NoError(t, err)
	_, err = store.VerifyToken(ctx, created.Token)
	require.NoError(t, err)

	// DB generation change (restore/rollback) force-disables external access.
	disabled, err = store.ReconcileDBGeneration(ctx, "restored-11111111-1111-1111-1111-111111111111.db")
	require.NoError(t, err)
	require.True(t, disabled)
	cfg, err = store.GetConfig(ctx)
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
	require.True(t, cfg.Paused)
	_, err = store.VerifyToken(ctx, created.Token)
	require.Error(t, err)

	// Re-enabling on new generation approves it, then revoking kills the token permanently.
	_, err = store.UpdateConfig(ctx, true, false, DefaultPort, "restored-11111111-1111-1111-1111-111111111111.db")
	require.NoError(t, err)
	require.NoError(t, store.RevokePrincipal(ctx, created.Principal.ID))
	_, err = store.VerifyToken(ctx, created.Token)
	require.Error(t, err)

	// Expired token is rejected.
	now := time.Now().UTC()
	store.now = func() time.Time { return now }
	expToken, err := store.CreateToken(ctx, CreateTokenInput{
		Label:   "Short Lived",
		Preset:  PresetObserver,
		TTLDays: 1,
	})
	require.NoError(t, err)
	store.now = func() time.Time { return now.Add(48 * time.Hour) }
	_, err = store.VerifyToken(ctx, expToken.Token)
	require.Error(t, err)

	// Audit log contains events without leaking raw token secrets.
	events, err := store.ListAudit(ctx, 20)
	require.NoError(t, err)
	require.NotEmpty(t, events)
	for _, ev := range events {
		require.NotContains(t, ev.ResourceID, created.Token)
		require.NotContains(t, ev.Operation, created.Token)
	}
}
