package desktop

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/computeruse"
)

func TestDisabledComputerUse(t *testing.T) {
	b := NewComputerUse(nil)
	require.False(t, b.Status("chat").Enabled)
	require.Error(t, b.StartDesktop("chat", "Safari: open example.com", "", true))
	require.Error(t, b.Decide("chat", "id", true))
	b.Stop()
}

func TestComputerUseAccess(t *testing.T) {
	var did []string
	b := NewComputerUse(nil)
	now := computeruse.Access{Supported: true, App: "Manifold"}
	b.system = accessSystem{
		read:       func() computeruse.Access { return now },
		request:    func(kind string) error { did = append(did, "ask "+kind); return nil },
		open:       func(kind string) error { did = append(did, "open "+kind); return nil },
		requestApp: func(bundle string) error { did = append(did, "app "+bundle); return nil },
	}
	b.SetSettingsPath(filepath.Join(t.TempDir(), computeruse.SettingsFileName), false)
	require.Equal(t, now, b.Access())

	ask := func() {
		_, err := b.RequestAccess()
		require.NoError(t, err)
	}
	ask()
	require.Equal(t, []string{"ask accessibility"}, did, "one question at a time")
	ask()
	require.Len(t, did, 1, "nothing is asked twice")
	now.Accessibility = true
	ask()
	require.Equal(t, []string{"ask accessibility", "ask screen"}, did)
	require.Equal(t, []string{"accessibility", "screen"}, b.Access().Asked)
	now.Screen = true
	ask()
	require.Len(t, did, 2)

	did = nil
	require.NoError(t, b.OpenAccess("screen"))
	require.NoError(t, b.RequestApp("com.apple.Safari"))
	require.Equal(t, []string{"open screen", "app com.apple.Safari"}, did)

	_, err := b.TestPicture()
	require.ErrorIs(t, err, errDesktopDisabled)

	now.Screen = false
	b.SetSettingsPath(filepath.Join(t.TempDir(), computeruse.SettingsFileName), false)
	b.system.request = func(string) error { return errors.New("refused") }
	_, err = b.RequestAccess()
	require.Error(t, err)
	require.Empty(t, b.Access().Asked, "a failed request can be repeated")
}
