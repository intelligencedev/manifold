//go:build sidebyside && !desktoptest

package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/desktop"
)

// The installed app forwards launches that share its instance ID, so this
// edition must never use it.
func TestSideBySideEditionHasItsOwnInstance(t *testing.T) {
	t.Parallel()
	require.Equal(t, "com.intelligence.manifold.refactor", instanceID)
	require.NotEqual(t, "com.intelligence.manifold.desktop", instanceID)
	require.Equal(t, "Manifold Refactor", appName)
	require.Equal(t, appName, windowOptions("darwin", desktop.DefaultWindowState()).Title)
	require.NoError(t, prepareProfile())
}
