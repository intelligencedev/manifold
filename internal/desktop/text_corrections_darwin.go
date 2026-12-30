//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework Foundation

void ManifoldDisableNativeTextCorrections(void);
int ManifoldNativeTextCorrectionsDisabled(void);
*/
import "C"

func disableNativeTextCorrections() {
	C.ManifoldDisableNativeTextCorrections()
}

func nativeTextCorrectionsDisabled() bool {
	return C.ManifoldNativeTextCorrectionsDisabled() == 1
}
