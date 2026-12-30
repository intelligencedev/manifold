package desktop

import "fmt"

type cameraAccessRequester func() (bool, error)

// CameraPermissions owns the operating-system permission preflight for
// desktop video capture.
type CameraPermissions struct {
	requestAccess cameraAccessRequester
}

// NewCameraPermissions constructs the native camera permission bridge.
func NewCameraPermissions() *CameraPermissions {
	return &CameraPermissions{requestAccess: requestCameraAccess}
}

// RequestAccess asks the operating system for camera access and reports
// whether capture may proceed.
func (p *CameraPermissions) RequestAccess() (bool, error) {
	granted, err := p.requestAccess()
	if err != nil {
		return false, fmt.Errorf("desktop: request camera access: %w", err)
	}
	return granted, nil
}
