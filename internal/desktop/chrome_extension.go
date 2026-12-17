package desktop

import (
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"

	chromebundle "manifold/extensions/browser"
	"manifold/internal/profile"
)

func (b *Browser) ChromeExtensionVersion() string { return chromebundle.Version() }

// InstallChromeExtension only prepares the folder. Chrome owns approval and
// installation. The webview cannot supply paths, commands or URLs.
func (b *Browser) InstallChromeExtension() (string, error) {
	if b == nil || b.configDir == nil || b.reveal == nil {
		return "", errors.New("desktop folder service unavailable")
	}
	root, err := b.configDir()
	if err != nil {
		return "", err
	}
	path, err := chromebundle.Install(filepath.Join(root, profile.SupportName, "Extensions"))
	if err != nil {
		return "", err
	}
	b.reveal(path)
	return path, nil
}

func revealChromeFolder(path string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/open", "-R", path)
	case "windows":
		cmd = exec.Command("explorer.exe", filepath.Dir(path))
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	// The path remains usable even on systems without a file manager.
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}
