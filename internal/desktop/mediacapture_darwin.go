//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -fblocks -x objective-c
#cgo LDFLAGS: -framework AVFoundation -framework Foundation -framework WebKit

int ManifoldInstallMediaCapturePermissionHandler(void);
*/
import "C"

func installMediaCapturePermissionHandler() bool {
	return C.ManifoldInstallMediaCapturePermissionHandler() == 1
}
