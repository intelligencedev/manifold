package profile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLocationCommitTakesEffectOnRestart(t *testing.T) {
	root := t.TempDir()
	lock := func() *Lock {
		l, err := Claim(t.Context(), filepath.Join(root, "run"))
		require.NoError(t, err)
		require.NoError(t, l.ActivateDesktop())
		t.Cleanup(func() { require.NoError(t, l.Release()) })
		return l
	}
	require.Error(t, Schedule(Locations{}, Locations{}))
	l := lock()
	original := ActiveLocations()
	require.Empty(t, original)
	bad := Locations{Database: "../other.db"}
	require.Error(t, Schedule(original, bad))
	next := Locations{Database: "restored-a4ad94b8-eaf7-4feb-8c4a-47bb63c68d38.db", Previous: "manifold.db", Workdir: t.TempDir()}
	require.Error(t, Schedule(original, next))
	require.NoError(t, os.WriteFile(filepath.Join(root, next.Database), []byte("copy"), 0600))
	require.NoError(t, Schedule(original, next))
	require.Equal(t, original, ActiveLocations())
	require.Error(t, Schedule(original, original))
	pending, err := NextLocations()
	require.NoError(t, err)
	require.Equal(t, next, pending)
	require.NoError(t, l.Release())
	l = lock()
	require.Equal(t, next, ActiveLocations())
	require.Error(t, Schedule(next, Locations{Database: next.Previous, Previous: next.Database}))
	require.NoError(t, os.WriteFile(filepath.Join(root, "manifold.db"), []byte("original"), 0600))
	require.NoError(t, Schedule(next, Locations{Database: next.Previous, Previous: next.Database}))
	require.NoError(t, l.Release())
	lock()
	require.Equal(t, "manifold.db", ActiveLocations().Database)
}

func TestAvailableBytes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	free, err := AvailableBytes(dir)
	require.NoError(t, err)
	require.Positive(t, free)
	_, err = AvailableBytes(filepath.Join(dir, "missing"))
	require.Error(t, err)
	require.NoDirExists(t, filepath.Join(dir, "missing"))
}
