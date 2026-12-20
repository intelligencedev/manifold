package computeruse

import (
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
)

// Rect represents a rectangle in logical points.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Point represents a 2D logical point.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// DeniedBundles blocks Manifold itself, its helper, password managers,
// Keychain, Settings, terminals and OS security agents.
var DeniedBundles = map[string]bool{
	"com.intelligence.manifold":           true,
	"com.intelligence.manifold.candidate": true,
	"com.intelligence.manifold.refactor":  true,
	"com.trycua.driver":                   true,
	"com.apple.keychainaccess":            true,
	"com.apple.systempreferences":         true,
	"com.apple.systemsettings":            true,
	"com.apple.securityagent":             true,
	"com.apple.coreservicesuiagent":       true,
	"com.apple.terminal":                  true,
	"com.googlecode.iterm2":               true,
	"dev.warp.warp-stable":                true,
	"io.alacritty":                        true,
	"com.1password.1password":             true,
	"com.agilebits.onepassword7":          true,
	"com.bitwarden.desktop":               true,
	"org.keepassxc.keepassxc":             true,
	"com.dashlane.dashlanephonefinal":     true,
}

// IsSecureElement reports whether an AX element represents a password or
// secure entry control whose pixels and value must be redacted.
func IsSecureElement(el Element) bool {
	if el.Secure {
		return true
	}
	role := strings.ToLower(el.Role)
	sub := strings.ToLower(el.Subrole)
	return role == "axsecuretextfield" || strings.Contains(sub, "secure") || strings.Contains(sub, "password")
}

// SecureRects returns window-local or screen-space bounding boxes of visible
// secure elements that must be masked before sending a screenshot to a model.
func SecureRects(elements []Element) []Rect {
	var rects []Rect
	for _, el := range elements {
		if el.Hidden || !IsSecureElement(el) {
			continue
		}
		if el.Frame.W > 0 && el.Frame.H > 0 {
			rects = append(rects, el.Frame)
		}
	}
	return rects
}

// MaskRectsToImage paints opaque dark masks over logical rects scaled into the
// target image's pixel coordinate space.
func MaskRectsToImage(src image.Image, rects []Rect, winBounds Rect) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, src, b.Min, draw.Src)
	if winBounds.W <= 0 || winBounds.H <= 0 {
		return dst
	}
	sx := float64(b.Dx()) / winBounds.W
	sy := float64(b.Dy()) / winBounds.H
	mask := color.RGBA{R: 15, G: 23, B: 42, A: 255}
	for _, r := range rects {
		x0 := b.Min.X + int(math.Floor((r.X-winBounds.X)*sx))
		y0 := b.Min.Y + int(math.Floor((r.Y-winBounds.Y)*sy))
		x1 := b.Min.X + int(math.Ceil((r.X+r.W-winBounds.X)*sx))
		y1 := b.Min.Y + int(math.Ceil((r.Y+r.H-winBounds.Y)*sy))
		mr := image.Rect(x0, y0, x1, y1).Intersect(b)
		if !mr.Empty() {
			draw.Draw(dst, mr, &image.Uniform{C: mask}, image.Point{}, draw.Src)
		}
	}
	return dst
}

// LabelDigest returns a SHA-256 hex digest of sensitive or arbitrary text so
// references can be bound without storing raw labels or field values.
func LabelDigest(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func deniedBundle(id string) bool {
	bundle := strings.ToLower(strings.TrimSpace(id))
	if AllowSelfMode() && strings.HasPrefix(bundle, "com.intelligence.manifold") {
		return false
	}
	return DeniedBundles[bundle] ||
		strings.HasPrefix(bundle, "com.intelligence.manifold") ||
		strings.HasPrefix(bundle, "com.agilebits.onepassword") ||
		bundle == "com.apple.passwords"
}

// IsDeniedBundle reports whether bundleID is blocked by the hard denylist.
func IsDeniedBundle(bundleID string) bool {
	return deniedBundle(bundleID)
}
