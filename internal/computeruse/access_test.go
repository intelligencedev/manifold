package computeruse

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAccessNamesWhatIsMissing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		accessibility, screen bool
		missing, pages        []string
		says                  string
	}{
		{false, false, []string{AccessAccessibility, AccessScreen}, []string{"Control", "Screen"}, "given Manifold the permission Control and Screen."},
		{true, false, []string{AccessScreen}, []string{"Screen"}, "the permission Screen."},
		{false, true, []string{AccessAccessibility}, []string{"Control"}, "the permission Control."},
		{true, true, nil, nil, "reopen Manifold"},
	} {
		access := Access{Supported: true, Accessibility: tc.accessibility, Screen: tc.screen, App: "Manifold", ControlPage: "Control", ScreenPage: "Screen"}
		require.Equal(t, tc.missing, access.Missing())
		require.Equal(t, tc.pages, access.MissingPages())
		require.Contains(t, access.Explain(), tc.says)
		require.Contains(t, access.ExplainApp("Safari"), "does not let Manifold control Safari yet")
	}
	require.Empty(t, Access{}.Missing(), "other systems need no permission")
}

func TestPageNamesFollowTheSystem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		major, minor    int
		control, screen string
		perApp          bool
	}{
		{14, 6, "Accessibility", "Screen Recording", false},
		{26, 5, "Accessibility", "Screen & System Audio Recording", false},
		{27, 2, "Device Control and Data Access", "Screen & System Audio Recording", false},
		{27, 3, "System & App Protection Override", "Screen & System Audio Recording", true},
		{28, 0, "System & App Protection Override", "Screen & System Audio Recording", true},
	} {
		control, screen, perApp := pageNames(tc.major, tc.minor)
		require.Equal(t, tc.control, control)
		require.Equal(t, tc.screen, screen)
		require.Equal(t, tc.perApp, perApp)
	}
}

// Asking about an app never prompts unless a person pressed the button.
func TestAppAccessRefusesUnknownAndProtectedApps(t *testing.T) {
	t.Parallel()
	require.False(t, AppAccess("not a bundle"))
	require.ErrorIs(t, RequestAppAccess("not a bundle"), ErrPrivacyDenied)
	require.ErrorIs(t, RequestAppAccess("com.apple.passwords"), ErrPrivacyDenied)
	require.ErrorIs(t, ErrAppAccess, ErrHostAccess)
	if accessibility, _ := HostAccess(); !accessibility {
		require.False(t, AppAccess("com.apple.Safari"))
	}
}

// Real requests would put a system question on the developer's screen.
func TestAccessRefusesUnknownPermissions(t *testing.T) {
	t.Parallel()
	require.ErrorIs(t, RequestAccess("camera"), errAccessKind)
	require.ErrorIs(t, OpenAccess(""), errAccessKind)
}

func TestReadAccessAgreesWithHostAccess(t *testing.T) {
	t.Parallel()
	access := ReadAccess()
	accessibility, screen := HostAccess()
	require.Equal(t, accessibility, access.Accessibility)
	require.Equal(t, screen, access.Screen)
	if access.Supported {
		require.NotEmpty(t, access.App)
	}
}
