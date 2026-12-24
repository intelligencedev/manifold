package computeruse

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSetupRemembersRequestsAndThePicture(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := NewSetup(dir)
	require.Empty(t, s.Asked())
	require.False(t, s.Picture())

	require.NoError(t, s.MarkAsked(AccessScreen))
	require.NoError(t, s.MarkAsked(AccessScreen))
	require.NoError(t, s.MarkPicture())
	again := NewSetup(dir)
	require.Equal(t, []string{AccessScreen}, again.Asked())
	require.True(t, again.Picture())
	info, err := os.Stat(filepath.Join(dir, SetupFileName))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	again.app = "/elsewhere/Manifold"
	require.False(t, again.Picture(), "a moved app has to be tested again")

	require.NoError(t, os.WriteFile(filepath.Join(dir, SetupFileName), []byte("{"), 0o600))
	require.False(t, s.Picture())
	require.Error(t, NewSetup(filepath.Join(dir, "missing")).MarkPicture())
}
