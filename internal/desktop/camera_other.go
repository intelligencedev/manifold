//go:build !darwin || !cgo

package desktop

func requestCameraAccess() (bool, error) {
	// Other desktop webviews retain their existing browser permission flow.
	return true, nil
}
