//go:build !sidebyside || desktoptest

package profile

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReleaseEditionUsesTheInstalledProfile(t *testing.T) {
	t.Parallel()
	require.Equal(t, ".manifold", DirectoryName)
	require.Equal(t, "Manifold", SupportName)
}
