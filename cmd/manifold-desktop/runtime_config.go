package main

import (
	"cmp"
	"log"
	"os"
	"path/filepath"
	"strings"

	"manifold/internal/computeruse"
	"manifold/internal/desktop"
	"manifold/internal/profile"
)

// configureDesktopRuntime prepares the process environment before the embedded
// backend starts. A Finder-launched .app inherits none of the user's login
// shell, so MCP servers that shell out to docker/npx cannot be found on PATH
// without this.
//
// MCP servers themselves are configured in the Settings UI and stored in the
// encrypted database; there is no config file to discover.
func configureDesktopRuntime() (bool, error) {
	// Capture host-only computer-use opt-in flags before removing them from child environments.
	envFlags := computeruse.Settings{
		Enabled:         computeruse.FeatureEnabled(),
		Foreground:      computeruse.ForegroundMode(),
		VirtualDisplay:  computeruse.VirtualDisplayMode(),
		AllowSelf:       computeruse.AllowSelfMode(),
		DecisionsFirst:  computeruse.DecisionsFirstMode(),
		DecisionsShadow: computeruse.DecisionsShadowMode(),
		DecisionsView:   computeruse.DecisionsView(),
		DryRun:          computeruse.DryRunMode(),
	}
	var saved computeruse.Settings
	if dir, err := profile.Directory(); err == nil {
		if loaded, loadErr := computeruse.LoadSettings(filepath.Join(dir, computeruse.SettingsFileName)); loadErr == nil {
			saved = loaded
		} else {
			log.Printf("load computer-use settings: %v", loadErr)
		}
	}
	effective := computeruse.Settings{
		Enabled:         saved.Enabled || envFlags.Enabled,
		Foreground:      saved.Foreground || envFlags.Foreground,
		VirtualDisplay:  saved.VirtualDisplay || envFlags.VirtualDisplay,
		AllowSelf:       saved.AllowSelf || envFlags.AllowSelf,
		DecisionsFirst:  saved.DecisionsFirst || envFlags.DecisionsFirst,
		DecisionsShadow: saved.DecisionsShadow || envFlags.DecisionsShadow,
		DecisionsView:   cmp.Or(saved.DecisionsView, envFlags.DecisionsView),
		DryRun:          saved.DryRun || envFlags.DryRun,
	}
	effective, conflict := computeruse.ResolveSettingsConflict(effective)
	if conflict != "" {
		log.Printf("computer-use flag conflict: %s", conflict)
	}
	computeruse.ApplyRuntimeFlags(effective)
	pilotEnabled := effective.Enabled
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
