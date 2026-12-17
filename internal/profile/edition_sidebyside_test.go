//go:build sidebyside && !desktoptest

package profile

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSideBySideEditionKeepsItsOwnProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	require.Equal(t, ".manifold-refactor", DirectoryName)
	require.Equal(t, "Manifold Refactor", SupportName)
	dir, err := Directory()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, ".manifold-refactor"), dir)
	require.NotEqual(t, filepath.Join(home, ".manifold"), dir)
}
