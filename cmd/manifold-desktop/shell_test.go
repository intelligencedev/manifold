package main

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v2/pkg/menu"

	"manifold/internal/desktop"
)

func TestApplicationMenuContainsNativeCommands(t *testing.T) {
	t.Parallel()

	applicationMenu := newNativeShell(nil, desktop.DefaultWindowState()).applicationMenu()
	require.Len(t, applicationMenu.Items, 5)
	require.Equal(t, menu.AppMenuRole, applicationMenu.Items[0].Role)
	require.Equal(t, menu.Role(menu.EditMenuRole), applicationMenu.Items[1].Role)
	require.Equal(t, "View", applicationMenu.Items[2].Label)
	require.Equal(t, "Go", applicationMenu.Items[3].Label)
	require.Equal(t, menu.Role(menu.WindowMenuRole), applicationMenu.Items[4].Role)

	viewItems := applicationMenu.Items[2].SubMenu.Items
	require.Equal(t, []string{"Command Palette…", "Toggle Sidebar"}, []string{
		viewItems[0].Label,
		viewItems[1].Label,
	})
	require.Equal(t, "k", viewItems[0].Accelerator.Key)

	goItems := applicationMenu.Items[3].SubMenu.Items
	require.Equal(t, "Chat", goItems[0].Label)
	require.Equal(t, "Projects", goItems[1].Label)
	require.Equal(t, "Specialists", goItems[2].Label)
	require.Equal(t, "Pulse", goItems[3].Label)
	require.True(t, goItems[4].IsSeparator())
	require.Equal(t, "Settings…", goItems[5].Label)
}
