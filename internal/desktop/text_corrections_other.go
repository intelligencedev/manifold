//go:build !darwin || !cgo

package desktop

func disableNativeTextCorrections() {}

func nativeTextCorrectionsDisabled() bool {
	return true
}
