//go:build windows

package desktop

// startDetached is not used on Windows yet: Relaunch.Available reports false
// there until the Windows lifecycle work adds a native relaunch.
func startDetached(string, ...string) error {
	return errRelaunchUnavailable
}
