//go:build !darwin || !cgo

package desktop

func requestMicrophoneAccess() (bool, error) {
	// Other desktop webviews retain their existing browser permission flow.
	return true, nil
}
