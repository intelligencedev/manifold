package main

import (
	"log"
	"os"
	"strings"

	"manifold/internal/computeruse"
	"manifold/internal/desktop"
)

// configureDesktopRuntime prepares the process environment before the embedded
// backend starts. A Finder-launched .app inherits none of the user's login
// shell, so MCP servers that shell out to docker/npx cannot be found on PATH
// without this.
//
// MCP servers themselves are configured in the Settings UI and stored in the
// encrypted database; there is no config file to discover.
func configureDesktopRuntime() (bool, error) {
	// Capture the host-only opt-in before removing it from child environments.
	pilotEnabled := computeruse.FeatureEnabled()
	// SDK clients read environment defaults internally, even with explicit
	// options. Start with only platform discovery data, before opening the
	// WebView, running a login shell or creating background clients. Child
	// processes may still receive settings explicitly supplied in the app.
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || name == "" || platformVariable(name) {
			continue
		}
		if err := os.Unsetenv(name); err != nil {
			return false, err
		}
	}
	if err := desktop.EnrichProcessPATH(); err != nil {
		log.Printf("enrich desktop PATH: %v", err)
	}
	return pilotEnabled, nil
}

func platformVariable(name string) bool {
	switch strings.ToUpper(name) {
	case "PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TMPDIR", "TERM",
		"__CFBUNDLEIDENTIFIER", "__CF_USER_TEXT_ENCODING", "CFFIXED_USER_HOME", "XPC_SERVICE_NAME", "XPC_FLAGS",
		"COMSPEC", "PATHEXT", "PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432",
		"SYSTEMDRIVE", "SYSTEMROOT", "TEMP", "TMP", "USERNAME", "WINDIR", "HOMEDRIVE", "HOMEPATH",
		"USERPROFILE", "LOCALAPPDATA", "APPDATA", "WEBVIEW2_USER_DATA_FOLDER", "PROCESSOR_ARCHITECTURE",
		"DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME":
		return true
	}
	return false
}
