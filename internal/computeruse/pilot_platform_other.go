//go:build !darwin || !cgo

package computeruse

func launchableBundle(string) bool { return false }
func runningBundle(string) string  { return "" }
func HostAccess() (bool, bool)     { return false, false }
func ReadAccess() Access           { return Access{} }
func requestAccess(string)         {}
func openAccess(string) bool       { return false }
func appTrusted(string, bool) bool { return false }
func AlertWindows() []uint32       { return nil }
func InstallStop() bool            { return false }
func TakeStop() bool               { return false }
func InputCount() uint64           { return 0 }

func InteractiveInputCount() uint64 { return InputCount() }
func RecentKeyboardInput() bool     { return false }

func webHandler(string) bool { return false }
func ForegroundPID() int     { return 0 }
