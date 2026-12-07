package chatterminal

import (
	"os/exec"
	"syscall"

	"github.com/UserExistsError/conpty"
	"golang.org/x/sys/windows"
)

type nativeShell struct {
	*conpty.ConPty
	processHandle windows.Handle
}

func startShell(dir string, cols, rows int) (process, string, error) {
	var shell string
	var err error
	for _, name := range []string{"pwsh.exe", "powershell.exe", "cmd.exe"} {
		shell, err = exec.LookPath(name)
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, "", err
	}
	p, err := conpty.Start(syscall.EscapeArg(shell), conpty.ConPtyWorkDir(dir), conpty.ConPtyDimensions(cols, rows))
	if err != nil {
		return nil, "", err
	}
	// Wait on our own handle: ending a shell closes ConPTY's process handle.
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(p.Pid()))
	if err != nil {
		_ = p.Close()
		return nil, "", err
	}
	return &nativeShell{p, h}, shell, nil
}
func (s *nativeShell) resize(cols, rows int) error { return s.Resize(cols, rows) }
func (s *nativeShell) wait() {
	defer windows.CloseHandle(s.processHandle)
	_, _ = windows.WaitForSingleObject(s.processHandle, windows.INFINITE)
}
