package sandbox

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/rs/zerolog/log"

	"manifold/internal/config"
)

type sandboxModeCtxKey struct{}

var (
	processModeMu sync.RWMutex
	processMode   config.SandboxMode
)

// SetProcessSandboxMode records the launch-resolved sandbox mode for the whole
// process. It is a process-level restriction resolved once at startup (flag >
// env > YAML): the first call wins and later attempts to install a different
// value fail, so no runtime path — settings API included — can loosen what the
// process was launched with. Tools consult it automatically through
// EffectiveSandboxMode.
func SetProcessSandboxMode(mode config.SandboxMode) error {
	normalized := mode.Effective()
	if !mode.Valid() {
		return fmt.Errorf("invalid sandbox mode %q", string(mode))
	}
	processModeMu.Lock()
	defer processModeMu.Unlock()
	if processMode != "" && processMode != normalized {
		return fmt.Errorf("sandbox mode already resolved as %q for this process; cannot change it to %q without a restart", processMode, normalized)
	}
	processMode = normalized
	return nil
}

// ProcessSandboxMode reports the launch-resolved mode, or empty when none has
// been installed (tests and libraries without a launch context).
func ProcessSandboxMode() config.SandboxMode {
	processModeMu.RLock()
	defer processModeMu.RUnlock()
	return processMode
}

// WithSandboxMode attaches a sandbox mode to a root server/CLI context. It is
// used by isolated tools before a process mode is installed. Once installed,
// the immutable process mode takes precedence over all context values.
func WithSandboxMode(ctx context.Context, mode config.SandboxMode) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, sandboxModeCtxKey{}, mode.Effective())
}

// SandboxModeFromContext returns the mode previously attached with
// WithSandboxMode. The boolean is false when no value is present.
func SandboxModeFromContext(ctx context.Context) (config.SandboxMode, bool) {
	if ctx == nil {
		return "", false
	}
	if v := ctx.Value(sandboxModeCtxKey{}); v != nil {
		if mode, ok := v.(config.SandboxMode); ok && mode.Valid() {
			return mode, true
		}
	}
	return "", false
}

// EffectiveSandboxMode returns the immutable process mode when installed.
// Before launch (isolated tools/tests), context and configured modes are folded
// conservatively; missing values default to enforced. Invalid configuration
// always fails closed in this fallback.
func EffectiveSandboxMode(ctx context.Context, configured config.SandboxMode) config.SandboxMode {
	// A production process has exactly one immutable launch mode. Reloaded
	// configs and request/delegate contexts cannot transition it in either
	// direction. The fold below supports isolated library use before launch.
	if process := ProcessSandboxMode(); process != "" {
		return process.Effective()
	}
	if configured != "" && !configured.Valid() {
		return config.SandboxModeEnforced
	}
	configuredSet := strings.TrimSpace(string(configured)) != ""
	ctxMode, hasCtx := SandboxModeFromContext(ctx)
	if configuredSet && hasCtx {
		return config.MoreRestrictive(configured, ctxMode)
	}
	if configuredSet {
		return configured.Effective()
	}
	if hasCtx {
		return ctxMode.Effective()
	}
	return config.SandboxModeEnforced
}

// PathConfinementEnabled reports whether argv sanitization and file-tool root
// confinement apply for this context/config pair.
func PathConfinementEnabled(ctx context.Context, configured config.SandboxMode) bool {
	return EffectiveSandboxMode(ctx, configured).PathConfinementEnabled()
}

// OSSandboxEnabled reports whether commands must be wrapped by an OS sandbox
// for this context/config pair.
func OSSandboxEnabled(ctx context.Context, configured config.SandboxMode) bool {
	return EffectiveSandboxMode(ctx, configured).OSSandboxEnabled()
}

// LogLaunch emits the one capability line every launch surface shares: the
// resolved mode and source, whether an OS wrapper is active, and whether path
// confinement is active. In off mode it additionally prints a prominent stderr
// warning that agents can modify any file the OS user can access and that child
// processes inherit the parent environment (including credentials).
func LogLaunch(res config.SandboxResolution) {
	log.Info().
		Str("mode", string(res.Mode)).
		Str("source", string(res.Source)).
		Bool("osSandbox", res.Mode.OSSandboxEnabled()).
		Bool("pathConfinement", res.Mode.PathConfinementEnabled()).
		Msg("sandbox_mode_resolved")
	if res.Mode.Effective() == config.SandboxModeOff {
		fmt.Fprintln(os.Stderr, "WARNING: sandbox mode off — agents can modify any file this OS user can access, and child processes inherit the parent environment (including credentials).")
	}
}

// SchemaPathHint returns tool-schema phrasing for path arguments matching the
// resolved process mode. Tool schemas are static per registration, and the mode
// is fixed at launch, so consulting the process mode keeps them truthful.
func SchemaPathHint() string {
	if ProcessSandboxMode().PathConfinementEnabled() {
		return "Path relative to the project root. Absolute paths and paths outside the project are rejected."
	}
	return "Path may be absolute or relative to the project root. In this launch mode (sandbox off) absolute paths and paths outside the project are allowed; normal OS permissions apply."
}

// SchemaCommandHint returns tool-schema phrasing for command/arg path arguments
// matching the resolved process mode.
func SchemaCommandHint() string {
	if ProcessSandboxMode().PathConfinementEnabled() {
		return "Path-like command arguments must stay inside the project workspace."
	}
	return "Absolute paths and paths outside the project are allowed in this launch mode (sandbox off)."
}
