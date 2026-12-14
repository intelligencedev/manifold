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

// RequestAccess asks the operating system for microphone access and reports
// whether capture may proceed.
func (p *MicrophonePermissions) RequestAccess() (bool, error) {
	granted, err := p.requestAccess()
	if err != nil {
		return false, fmt.Errorf("desktop: request microphone access: %w", err)
	}
	return granted, nil
}
