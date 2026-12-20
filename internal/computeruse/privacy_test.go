package computeruse

import (
	"image"
	"image/color"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsSecureElement(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		el   Element
		want bool
	}{
		{"secure flag", Element{Role: "AXTextField", Secure: true}, true},
		{"secure role", Element{Role: "AXSecureTextField"}, true},
		{"secure subrole", Element{Role: "AXTextField", Subrole: "AXSecureTextField"}, true},
		{"password subrole", Element{Role: "AXTextField", Subrole: "password"}, true},
		{"normal field", Element{Role: "AXTextField", Subrole: "AXSearchField"}, false},
		{"button", Element{Role: "AXButton", Title: "Password Reset"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, IsSecureElement(tc.el))
		})
	}
}

func TestSecureRectsExcludesHiddenAndEmpty(t *testing.T) {
	t.Parallel()
	elements := []Element{
		{Role: "AXSecureTextField", Frame: Rect{X: 10, Y: 20, W: 100, H: 30}},
		{Role: "AXSecureTextField", Hidden: true, Frame: Rect{X: 10, Y: 60, W: 100, H: 30}},
		{Role: "AXSecureTextField", Frame: Rect{X: 10, Y: 100, W: 0, H: 30}},
		{Role: "AXTextField", Frame: Rect{X: 10, Y: 140, W: 100, H: 30}},
		{Role: "AXTextField", Secure: true, Frame: Rect{X: 50, Y: 180, W: 80, H: 24}},
	}
	rects := SecureRects(elements)
	require.Equal(t, []Rect{
		{X: 10, Y: 20, W: 100, H: 30},
		{X: 50, Y: 180, W: 80, H: 24},
	}, rects)
}

func TestMaskRectsToImageScalesAndMasksOnlyTargetRects(t *testing.T) {
	t.Parallel()
	src := image.NewRGBA(image.Rect(0, 0, 200, 100))
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	for y := range 100 {
		for x := range 200 {
			src.SetRGBA(x, y, white)
		}
	}

	// Logical window is 100x50, so scale factor is 2x in both axes.
	dst := MaskRectsToImage(src, []Rect{{X: 10, Y: 10, W: 20, H: 10}}, Rect{X: 0, Y: 0, W: 100, H: 50})

	// Inside scaled rect [20..60, 20..40) must be masked.
	require.Equal(t, color.RGBA{R: 15, G: 23, B: 42, A: 255}, dst.RGBAAt(30, 30))
	// Outside must stay untouched white.
	require.Equal(t, white, dst.RGBAAt(5, 5))
	require.Equal(t, white, dst.RGBAAt(150, 80))

	// Invalid winBounds returns an unmodified copy.
	same := MaskRectsToImage(src, []Rect{{X: 0, Y: 0, W: 10, H: 10}}, Rect{})
	require.Equal(t, white, same.RGBAAt(5, 5))
}

func TestLabelDigest(t *testing.T) {
	t.Parallel()
	d1 := LabelDigest("secret")
	d2 := LabelDigest("secret")
	d3 := LabelDigest("other")
	require.Len(t, d1, 64)
	require.Equal(t, d1, d2)
	require.NotEqual(t, d1, d3)
}

func TestIsDeniedBundle(t *testing.T) {
	t.Parallel()
	denied := []string{
		"com.intelligence.manifold",
		"COM.INTELLIGENCE.MANIFOLD.REFACTOR",
		"com.intelligence.manifold.custom",
		"com.trycua.driver",
		"com.apple.keychainaccess",
		"com.apple.Passwords",
		"com.apple.systemsettings",
		"com.apple.securityagent",
		"com.apple.Terminal",
		"com.1password.1password",
		"com.agilebits.onepassword8",
		"com.bitwarden.desktop",
	}
	for _, id := range denied {
		require.True(t, IsDeniedBundle(id), "expected denied: %s", id)
	}
	allowed := []string{
		"com.apple.Safari",
		"com.apple.calculator",
		"com.apple.TextEdit",
		"com.apple.Notes",
		"com.apple.finder",
	}
	for _, id := range allowed {
		require.False(t, IsDeniedBundle(id), "expected allowed: %s", id)
	}
}

func TestAllowSelfModeOnlyUnblocksManifold(t *testing.T) {
	t.Setenv(EnvComputerUseAllowSelf, "")
	require.False(t, AllowSelfMode())
	require.True(t, IsDeniedBundle("com.intelligence.manifold"))
	require.True(t, IsDeniedBundle("com.intelligence.manifold.refactor"))

	t.Setenv(EnvComputerUseAllowSelf, "true")
	require.False(t, AllowSelfMode())
	require.True(t, IsDeniedBundle("com.intelligence.manifold"))

	t.Setenv(EnvComputerUseAllowSelf, "1")
	require.True(t, AllowSelfMode())
	require.False(t, IsDeniedBundle("com.intelligence.manifold"))
	require.False(t, IsDeniedBundle("COM.INTELLIGENCE.MANIFOLD.REFACTOR"))
	require.False(t, IsDeniedBundle("com.intelligence.manifold.custom"))

	// Other protected bundles remain denied even when self-control is enabled.
	for _, id := range []string{
		"com.trycua.driver",
		"com.apple.keychainaccess",
		"com.apple.Passwords",
		"com.apple.systemsettings",
		"com.apple.securityagent",
		"com.apple.Terminal",
		"com.1password.1password",
	} {
		require.True(t, IsDeniedBundle(id), "expected still denied: %s", id)
	}
}
