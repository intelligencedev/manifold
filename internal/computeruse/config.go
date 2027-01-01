// Package computeruse implements the isolated desktop pilot for Manifold. It owns binary trust verification, private
// stdio MCP transport, local capability grants, desktop lease isolation,
// scoped observation/grounding, privacy gating, preflight checks and strategy
// validation. It stays independent of Wails, HTTP and legacy packages.
package computeruse

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

// EnvComputerUseDryRun enables visual dry-run preview mode (shows click/path
// overlays without dispatching mutating OS input) when set strictly to "1".
const EnvComputerUseDryRun = "MANIFOLD_COMPUTER_USE_DRY_RUN"

// Operational budgets and limits for native computer use.
const (
	StoppingBudget           = 100 * time.Millisecond
	FenceBudget              = 2 * time.Second
	DefaultMaxElements       = 500
	DefaultMaxNodes          = 4096
	DefaultAXTimeoutMs       = 3000
	DefaultMaxImageDimension = 1280
	DefaultObserveTimeout    = 5 * time.Second
	DefaultMaxSteps          = 45
	DefaultOperationTimeout  = 5 * time.Minute
	DefaultApprovalExpiry    = 60 * time.Second
	DefaultMaxFrameBytes     = 24 << 20 // 24 MiB per JSON-RPC frame (accommodates screenshots + AX trees)
	DefaultSlidingImages     = 2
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

const EnvComputerUseDecisionsFirst = "MANIFOLD_COMPUTER_USE_DECISIONS_FIRST"

var runtimeDecisionsFirst atomic.Pointer[bool]

// DecisionsFirstMode reports the desktop selector setting for new operations.
func DecisionsFirstMode() bool {
	if p := runtimeDecisionsFirst.Load(); p != nil {
		return *p
	}
	return os.Getenv(EnvComputerUseDecisionsFirst) == "1"
}

const EnvComputerUseDecisionsShadow = "MANIFOLD_COMPUTER_USE_DECISIONS_SHADOW"

var runtimeDecisionsShadow atomic.Pointer[bool]

// DecisionsShadowMode reports the desktop selector setting for new operations.
func DecisionsShadowMode() bool {
	if p := runtimeDecisionsShadow.Load(); p != nil {
		return *p
	}
	return os.Getenv(EnvComputerUseDecisionsShadow) == "1"
}

// EnvComputerUseDecisionsView sets what the desktop selector sees besides text.
const EnvComputerUseDecisionsView = "MANIFOLD_COMPUTER_USE_DECISIONS_VIEW"

// What the desktop selector can see. Both send window screenshots to the
// Decisions endpoint, so neither is on by default.
const (
	ViewScreenshot = "screenshot"
	ViewVideo      = "video"
)

var runtimeDecisionsView atomic.Pointer[string]

// DecisionsView reports what the desktop selector sees besides text in new
// operations: ViewScreenshot, ViewVideo or, with "", nothing.
func DecisionsView() string {
	view := os.Getenv(EnvComputerUseDecisionsView)
	if p := runtimeDecisionsView.Load(); p != nil {
		view = *p
	}
	if !validView(view) {
		return ""
	}
	return view
}

func validView(view string) bool {
	return view == "" || view == ViewScreenshot || view == ViewVideo
}

// EnvComputerUseVisionProfileID optionally routes desktop vision steps to a
// configured llama.cpp-omni Realtime profile ID.
const EnvComputerUseVisionProfileID = "MANIFOLD_COMPUTER_USE_VISION_PROFILE_ID"

var (
	runtimeForeground      atomic.Pointer[bool]
	runtimeVirtualDisplay  atomic.Pointer[bool]
	runtimeAllowSelf       atomic.Pointer[bool]
	runtimeDryRun          atomic.Pointer[bool]
	runtimeVisionProfileID atomic.Pointer[string]
)

// VisionProfileID reports the optional Realtime multimodal profile ID used for
// desktop vision planning. Empty means use the active chat agent's model.
func VisionProfileID() string {
	if p := runtimeVisionProfileID.Load(); p != nil {
		return strings.TrimSpace(*p)
	}
	return strings.TrimSpace(os.Getenv(EnvComputerUseVisionProfileID))
}

// FeatureEnabled reports whether MANIFOLD_FEATURE_COMPUTER_USE is explicitly "1".
func FeatureEnabled() bool {
	return os.Getenv(EnvFeatureComputerUse) == "1"
}

// ForegroundMode reports whether opt-in foreground watch mode is active
// (via Settings override or MANIFOLD_COMPUTER_USE_FOREGROUND=1).
func ForegroundMode() bool {
	if p := runtimeForeground.Load(); p != nil {
		return *p
	}
	return os.Getenv(EnvComputerUseForeground) == "1"
}

// VirtualDisplayMode reports whether session-scoped virtual display isolation
// is active (via Settings override or MANIFOLD_COMPUTER_USE_VIRTUAL_DISPLAY=1).
func VirtualDisplayMode() bool {
	if p := runtimeVirtualDisplay.Load(); p != nil {
		return *p
	}
	return os.Getenv(EnvComputerUseVirtualDisplay) == "1"
}

// AllowSelfMode reports whether self-control is active
// (via Settings override or MANIFOLD_COMPUTER_USE_ALLOW_SELF=1).
func AllowSelfMode() bool {
	if p := runtimeAllowSelf.Load(); p != nil {
		return *p
	}
	return os.Getenv(EnvComputerUseAllowSelf) == "1"
}

// DryRunMode reports whether visual dry-run preview mode is active
// (via Settings override or MANIFOLD_COMPUTER_USE_DRY_RUN=1).
func DryRunMode() bool {
	if p := runtimeDryRun.Load(); p != nil {
		return *p
	}
	return os.Getenv(EnvComputerUseDryRun) == "1"
}

// ApplyRuntimeFlags updates the in-process runtime flag overrides for new
// desktop operations.
func ApplyRuntimeFlags(s Settings) {
	fg := s.Foreground
	vd := s.VirtualDisplay
	if fg && vd {
		// Foreground watch mode takes precedence when both are set.
		vd = false
	}
	self := s.AllowSelf
	dry := s.DryRun
	visionProfile := strings.TrimSpace(s.VisionProfileID)
	runtimeForeground.Store(&fg)
	runtimeVirtualDisplay.Store(&vd)
	runtimeAllowSelf.Store(&self)
	runtimeDecisionsFirst.Store(&s.DecisionsFirst)
	runtimeDecisionsShadow.Store(&s.DecisionsShadow)
	runtimeDecisionsView.Store(&s.DecisionsView)
	runtimeVisionProfileID.Store(&visionProfile)
	runtimeDryRun.Store(&dry)
}

// ResetRuntimeFlags clears in-process overrides so flags fall back to env vars.
func ResetRuntimeFlags() {
	runtimeForeground.Store(nil)
	runtimeVirtualDisplay.Store(nil)
	runtimeAllowSelf.Store(nil)
	runtimeDecisionsFirst.Store(nil)
	runtimeDecisionsShadow.Store(nil)
	runtimeDecisionsView.Store(nil)
	runtimeVisionProfileID.Store(nil)
	runtimeDryRun.Store(nil)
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
