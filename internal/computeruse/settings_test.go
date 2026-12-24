package computeruse

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSettingsLoadSaveAndConflictHandling(t *testing.T) {
	t.Cleanup(ResetRuntimeFlags)
	t.Setenv(EnvComputerUseForeground, "")
	t.Setenv(EnvComputerUseVirtualDisplay, "")
	t.Setenv(EnvComputerUseAllowSelf, "")

	path := filepath.Join(t.TempDir(), SettingsFileName)

	// Missing file returns zero-value defaults.
	got, err := LoadSettings(path)
	require.NoError(t, err)
	require.Equal(t, Settings{}, got)

	// Conflicting flags are rejected by ValidateSettings and SaveSettings.
	conflict := Settings{Enabled: true, Foreground: true, VirtualDisplay: true}
	require.ErrorIs(t, ValidateSettings(conflict), ErrConflictingFlags)
	require.ErrorIs(t, SaveSettings(path, conflict), ErrConflictingFlags)

	// ResolveSettingsConflict picks foreground over virtual display.
	resolved, msg := ResolveSettingsConflict(conflict)
	require.True(t, resolved.Foreground)
	require.False(t, resolved.VirtualDisplay)
	require.NotEmpty(t, msg)

	// Valid settings persist atomically and apply live runtime overrides.
	want := Settings{Enabled: true, Foreground: false, VirtualDisplay: true, AllowSelf: true}
	require.NoError(t, SaveSettings(path, want))
	got, err = LoadSettings(path)
	require.NoError(t, err)
	require.Equal(t, want, got)
	require.False(t, ForegroundMode())
	require.True(t, VirtualDisplayMode())
	require.True(t, AllowSelfMode())

	// Switching to foreground updates live runtime flags immediately.
	want2 := Settings{Enabled: false, Foreground: true, VirtualDisplay: false, AllowSelf: false}
	require.NoError(t, SaveSettings(path, want2))
	require.True(t, ForegroundMode())
	require.False(t, VirtualDisplayMode())
	require.False(t, AllowSelfMode())

	// ResetRuntimeFlags falls back to env vars.
	ResetRuntimeFlags()
	require.False(t, ForegroundMode())
	require.False(t, VirtualDisplayMode())
	require.False(t, AllowSelfMode())
}

func TestDesktopDecisionsModes(t *testing.T) {
	ResetRuntimeFlags()
	t.Cleanup(ResetRuntimeFlags)
	t.Setenv(EnvComputerUseDecisionsFirst, "1")
	t.Setenv(EnvComputerUseDecisionsShadow, "1")
	require.True(t, DecisionsFirstMode())
	require.True(t, DecisionsShadowMode())
	ApplyRuntimeFlags(Settings{})
	require.False(t, DecisionsFirstMode())
	require.False(t, DecisionsShadowMode())
	p := filepath.Join(t.TempDir(), "desktop.json")
	require.NoError(t, SaveSettings(p, Settings{DecisionsShadow: true}))
	loaded, err := LoadSettings(p)
	require.NoError(t, err)
	require.True(t, loaded.DecisionsShadow)
	require.True(t, DecisionsShadowMode())
	require.False(t, DecisionsFirstMode())
	ResetRuntimeFlags()
	require.True(t, DecisionsFirstMode())
}
