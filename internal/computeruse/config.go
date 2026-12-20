// Package computeruse implements the isolated desktop pilot for Manifold. It owns binary trust verification, private
// stdio MCP transport, local capability grants, desktop lease isolation,
// scoped observation/grounding, privacy gating, preflight checks and strategy
// validation. It stays independent of Wails, HTTP and legacy packages.
package computeruse

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// EnvFeatureComputerUse enables the desktop pilot when set
// strictly to "1". It is disabled by default.
const EnvFeatureComputerUse = "MANIFOLD_FEATURE_COMPUTER_USE"

// EnvComputerUseForeground enables opt-in watch mode when set strictly to "1",
// calling bring_to_front once when binding a target app window while keeping
// action delivery_mode set to "background".
const EnvComputerUseForeground = "MANIFOLD_COMPUTER_USE_FOREGROUND"

// EnvComputerUseVirtualDisplay enables session-scoped off-screen virtual
// display isolation (agent_display + set_window_frame) when set strictly to "1".
const EnvComputerUseVirtualDisplay = "MANIFOLD_COMPUTER_USE_VIRTUAL_DISPLAY"

// EnvComputerUseAllowSelf permits Manifold to drive itself (including its own
// PID) when set strictly to "1". Off by default.
const EnvComputerUseAllowSelf = "MANIFOLD_COMPUTER_USE_ALLOW_SELF"

// Operational budgets and limits for native computer use.
const (
	StoppingBudget           = 100 * time.Millisecond
	FenceBudget              = 2 * time.Second
	DefaultMaxElements       = 500
	DefaultMaxNodes          = 4096
	DefaultAXTimeoutMs       = 3000
	DefaultMaxImageDimension = 1440
	DefaultObserveTimeout    = 5 * time.Second
	DefaultMaxSteps          = 45
	DefaultOperationTimeout  = 5 * time.Minute
	DefaultApprovalExpiry    = 60 * time.Second
	DefaultMaxFrameBytes     = 24 << 20 // 24 MiB per JSON-RPC frame (accommodates screenshots + AX trees)
	DefaultSlidingImages     = 3
)

// Pinned release metadata for the unmodified cua-driver 0.76.8 binary on macOS.
const (
	BundledDriverRelativePath     = "../Helpers/CuaDriver.app/Contents/MacOS/cua-driver"
	PinnedReleaseDriverPath       = "/Applications/CuaDriver.app/Contents/MacOS/cua-driver"
	PinnedReleaseDriverTeamID     = "YCK386LBJ7"
	PinnedReleaseDriverIdentifier = "com.trycua.driver"
	PinnedReleaseDriverSHA256     = "0d4df5e8ced07742e827437c335ecaa0ca1300e0fbc4dbae3b33f211e2aedd7d"
)

// Mode identifies the computer-use strategy mode.
type Mode string

const (
	ModeAccessibilityOnly Mode = "accessibility_only"
	ModeVisionFirst       Mode = "vision_first"
	ModeHybrid            Mode = "hybrid"
)

// FeatureEnabled reports whether MANIFOLD_FEATURE_COMPUTER_USE is explicitly "1".
func FeatureEnabled() bool {
	return os.Getenv(EnvFeatureComputerUse) == "1"
}

// ForegroundMode reports whether MANIFOLD_COMPUTER_USE_FOREGROUND is explicitly "1".
func ForegroundMode() bool {
	return os.Getenv(EnvComputerUseForeground) == "1"
}

// VirtualDisplayMode reports whether MANIFOLD_COMPUTER_USE_VIRTUAL_DISPLAY is explicitly "1".
func VirtualDisplayMode() bool {
	return os.Getenv(EnvComputerUseVirtualDisplay) == "1"
}

// AllowSelfMode reports whether MANIFOLD_COMPUTER_USE_ALLOW_SELF is explicitly "1".
func AllowSelfMode() bool {
	return os.Getenv(EnvComputerUseAllowSelf) == "1"
}

// DriverTrustConfig pins the helper binary location and integrity requirements.
// Release and development configurations are intentionally distinct so
// inherited environment overrides cannot downgrade trust checks.
type DriverTrustConfig struct {
	Profile                string // "release" or "development"
	PinnedPath             string
	ExpectedSHA256         string
	ExpectedTeamID         string
	ExpectedIdentifier     string
	RequireHardenedRuntime bool
	RequireOwnerCheck      bool
	ExpectedUID            int
	CheckOwnerUID          bool
	AllowSymlink           bool
	SkipCodesign           bool // allowed only in profile=="development" unit tests
}

// DefaultReleaseDriverConfig returns the pinned release trust configuration for
// the unmodified cua-driver helper.
func DefaultReleaseDriverConfig() DriverTrustConfig {
	return DriverTrustConfig{
		Profile:                "release",
		PinnedPath:             PinnedReleaseDriverPath,
		ExpectedSHA256:         PinnedReleaseDriverSHA256,
		ExpectedTeamID:         PinnedReleaseDriverTeamID,
		ExpectedIdentifier:     PinnedReleaseDriverIdentifier,
		RequireHardenedRuntime: true,
		RequireOwnerCheck:      true,
		AllowSymlink:           false,
	}
}

// ResolveDriverConfig prefers the unmodified cua-driver binary bundled inside
// Manifold.app/Contents/Helpers/cua-driver (embedded mode, inheriting Manifold's
// own macOS TCC grants), falling back to /Applications/CuaDriver.app for local
// development or test environments where the helper is not bundled.
func ResolveDriverConfig() (cfg DriverTrustConfig, embedded bool) {
	cfg = DefaultReleaseDriverConfig()
	if exe, err := os.Executable(); err == nil {
		bundled := filepath.Clean(filepath.Join(filepath.Dir(exe), BundledDriverRelativePath))
		if info, statErr := os.Stat(bundled); statErr == nil && info.Mode().IsRegular() {
			cfg.PinnedPath = bundled
			return cfg, true
		}
	}
	return cfg, false
}

// MinimalEnv constructs a minimal child environment stripped of inherited
// loader, proxy, and driver overrides.
func MinimalEnv(base []string) []string {
	allowed := map[string]string{
		"PATH": "/usr/bin:/bin",
	}
	for _, kv := range base {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "HOME", "TMPDIR", "USER", "LOGNAME", "LANG", "LC_ALL":
			allowed[k] = v
		}
	}
	out := make([]string, 0, len(allowed))
	for _, k := range []string{"PATH", "HOME", "TMPDIR", "USER", "LOGNAME", "LANG", "LC_ALL"} {
		if v, ok := allowed[k]; ok && v != "" {
			out = append(out, k+"="+v)
		}
	}
	return out
}
