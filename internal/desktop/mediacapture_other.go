//go:build !darwin || !cgo

package desktop

// Other webviews route media-capture permission through their own browser flow,
// so there is no delegate gap to close.
func installMediaCapturePermissionHandler() bool { return true }
