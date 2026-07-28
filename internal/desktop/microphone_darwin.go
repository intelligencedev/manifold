//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework AVFoundation -framework Foundation

int ManifoldRequestMicrophoneAccess(void);
*/
import "C"

func requestMicrophoneAccess() (bool, error) {
	return C.ManifoldRequestMicrophoneAccess() == 1, nil
}
