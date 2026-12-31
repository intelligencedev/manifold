//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework AVFoundation -framework Foundation

int ManifoldRequestCameraAccess(void);
*/
import "C"

func requestCameraAccess() (bool, error) {
	return C.ManifoldRequestCameraAccess() == 1, nil
}
