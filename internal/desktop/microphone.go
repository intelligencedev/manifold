package desktop

import "fmt"

type microphoneAccessRequester func() (bool, error)

// MicrophonePermissions owns the operating-system permission preflight for
// desktop audio capture.
type MicrophonePermissions struct {
	requestAccess microphoneAccessRequester
}

// NewMicrophonePermissions constructs the native microphone permission bridge.
func NewMicrophonePermissions() *MicrophonePermissions {
	return &MicrophonePermissions{requestAccess: requestMicrophoneAccess}
}

// EnableWebViewMediaCapture closes the webview's media-capture permission gap so
// getUserMedia can succeed once the operating system has granted access.
//
// Granting microphone access at the OS level is not sufficient on its own: the
// webview performs its own permission check first and denies capture when its
// delegate does not answer. It reports whether capture can now be granted.
func EnableWebViewMediaCapture() bool {
	return installMediaCapturePermissionHandler()
}

// RequestAccess asks the operating system for microphone access and reports
// whether capture may proceed.
func (p *MicrophonePermissions) RequestAccess() (bool, error) {
	granted, err := p.requestAccess()
	if err != nil {
		return false, fmt.Errorf("desktop: request microphone access: %w", err)
	}
	return granted, nil
}
