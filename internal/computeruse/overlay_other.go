//go:build !darwin || !cgo

package computeruse

// ShowClickOverlay is a no-op on non-macOS builds.
func ShowClickOverlay(Point, string, bool) {}

// ShowPathOverlay is a no-op on non-macOS builds.
func ShowPathOverlay([]Point, string, bool) {}

// ClearOverlay is a no-op on non-macOS builds.
func ClearOverlay() {}
