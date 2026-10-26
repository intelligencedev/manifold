package config

import (
	"fmt"
	"os"
	"strings"
)

// SandboxMode selects how much of Manifold's execution sandbox is active for
// the lifetime of the process. It is resolved once at launch (flag > env >
// YAML) and cannot change afterwards; changing the persistent mode
// requires a restart with different launch inputs.
type SandboxMode string

const (
	// SandboxModeEnforced requires the OS command sandbox on supported
	// platforms and keeps workspace path confinement. This is the default and
	// the fail-closed fallback for any invalid or missing value.
	SandboxModeEnforced SandboxMode = "enforced"
	// SandboxModePermissive disables the OS command wrapper but keeps argv and
	// file-tool path confinement. It is the compatibility meaning of the
	// deprecated exec.sandbox.enabled=false.
	SandboxModePermissive SandboxMode = "permissive"
	// SandboxModeOff disables the OS command wrapper, argv path rewriting, and
	// file-tool root confinement. Command policy, approvals, and unrelated
	// execution authorization rules remain active. Only an explicit launch
	// selection can choose this mode.
	SandboxModeOff SandboxMode = "off"
)

// SandboxModeEnvVar is the environment override applied centrally by Load.
// An empty or whitespace-only value is treated as unset.
const SandboxModeEnvVar = "MANIFOLD_SANDBOX_MODE"

// SandboxModeSource identifies where the resolved launch mode came from.
type SandboxModeSource string

// String returns the canonical mode value for logging and status projection.
func (m SandboxMode) String() string {
	return string(m.Effective())
}

const (
	SandboxSourceDefault SandboxModeSource = "default"
	SandboxSourceConfig  SandboxModeSource = "config"
	SandboxSourceEnv     SandboxModeSource = "env"
	SandboxSourceFlag    SandboxModeSource = "flag"
	SandboxSourceDesktop SandboxModeSource = "desktop"
)

// SandboxResolution is the launch-time resolution of the sandbox mode. It is
// retained for runtime status/settings reporting; the process never changes it
// after launch.
type SandboxResolution struct {
	Mode   SandboxMode       `json:"mode"`
	Source SandboxModeSource `json:"source"`
}

// ValidSandboxModes lists the accepted mode values in display order.
func ValidSandboxModes() []string {
	return []string{string(SandboxModeEnforced), string(SandboxModePermissive), string(SandboxModeOff)}
}

// ParseSandboxMode parses and validates a mode value. Surrounding whitespace is
// trimmed and values are case-insensitive. Empty input is an error here; use
// the legacy mapping when a mode was simply omitted.
func ParseSandboxMode(value string) (SandboxMode, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch SandboxMode(normalized) {
	case SandboxModeEnforced, SandboxModePermissive, SandboxModeOff:
		return SandboxMode(normalized), nil
	case "":
		return "", fmt.Errorf("sandbox mode is empty; expected one of %s", strings.Join(ValidSandboxModes(), ", "))
	default:
		return "", fmt.Errorf("invalid sandbox mode %q; expected one of %s", value, strings.Join(ValidSandboxModes(), ", "))
	}
}

// Effective returns the mode itself when valid and fails closed to enforced for
// any invalid value. Runtime lookups must never fall through to off.
func (m SandboxMode) Effective() SandboxMode {
	switch m {
	case SandboxModeEnforced, SandboxModePermissive, SandboxModeOff:
		return m
	default:
		return SandboxModeEnforced
	}
}

// Valid reports whether the mode is one of the accepted values.
func (m SandboxMode) Valid() bool {
	switch m {
	case SandboxModeEnforced, SandboxModePermissive, SandboxModeOff:
		return true
	default:
		return false
	}
}

// rank orders modes by restrictiveness: enforced < permissive < off. Invalid
// values rank as enforced so tightening comparisons fail closed.
func (m SandboxMode) rank() int {
	switch m.Effective() {
	case SandboxModeOff:
		return 2
	case SandboxModePermissive:
		return 1
	default:
		return 0
	}
}

// MoreRestrictive returns the more restrictive of two modes: the smaller rank
// under enforced < permissive < off. Invalid values behave as enforced (most
// restrictive), so a defensive lookup can only tighten, never loosen.
func MoreRestrictive(a, b SandboxMode) SandboxMode {
	if a.rank() <= b.rank() {
		return a.Effective()
	}
	return b.Effective()
}

// OSSandboxEnabled reports whether commands are wrapped by an OS sandbox.
// Only the enforced mode attempts sandbox-exec/bwrap.
func (m SandboxMode) OSSandboxEnabled() bool {
	return m.Effective() == SandboxModeEnforced
}

// PathConfinementEnabled reports whether argv sanitization and file-tool root
// confinement remain active. off disables both.
func (m SandboxMode) PathConfinementEnabled() bool {
	return m.Effective() != SandboxModeOff
}

// InheritParentEnv reports whether prepared commands inherit the real parent
// environment (including PATH and HOME) instead of the synthetic workspace
// environment. Only off does; this is an explicit, documented consequence of
// the mode and can expose user-level credentials to child processes.
func (m SandboxMode) InheritParentEnv() bool {
	return m.Effective() == SandboxModeOff
}

// SandboxModeFromLegacyEnabled maps the deprecated exec.sandbox.enabled alias
// to a mode. Omitted/true maps to enforced; false maps to permissive — never to
// off, which requires an explicit mode selection.
func SandboxModeFromLegacyEnabled(enabled *bool) SandboxMode {
	if enabled != nil && !*enabled {
		return SandboxModePermissive
	}
	return SandboxModeEnforced
}

// LegacyEnabled derives the deprecated enabled alias from a mode for old
// readers: true only for enforced.
func (m SandboxMode) LegacyEnabled() *bool {
	enabled := m.Effective() == SandboxModeEnforced
	return &enabled
}

// NormalizeSandboxMode fills absent values and canonicalizes the pair:
//   - an explicit mode wins and re-derives the deprecated alias, so old readers
//     observe a consistent value,
//   - an absent mode derives from the legacy enabled alias.
//
// An explicit mode always wins over the deprecated alias.
func NormalizeSandboxMode(s *ExecSandboxConfig) {
	if s == nil {
		return
	}
	if strings.TrimSpace(string(s.Mode)) != "" {
		if mode, err := ParseSandboxMode(string(s.Mode)); err == nil {
			s.Mode = mode
			s.Enabled = mode.LegacyEnabled()
		}
		// Invalid explicit mode: leave it for validation to reject; runtime
		// lookups fail closed to enforced.
		return
	}
	s.Mode = SandboxModeFromLegacyEnabled(s.Enabled)
	s.Enabled = s.Mode.LegacyEnabled()
}

// ValidateSandboxModePair validates an explicit mode. The deprecated enabled
// alias never overrides an explicit mode, even when both fields are supplied.
func ValidateSandboxModePair(s ExecSandboxConfig) error {
	raw := strings.TrimSpace(string(s.Mode))
	if raw == "" {
		return nil
	}
	_, err := ParseSandboxMode(raw)
	return err
}

// ValidateSandboxMode validates an explicit mode. It
// is the defensive check used by validateConfigExec and the settings/config
// source paths so a bad value produces a useful error before the next restart.
func ValidateSandboxMode(s ExecSandboxConfig) error {
	return ValidateSandboxModePair(s)
}

// EffectiveMode returns the resolved mode for runtime lookups. An explicit,
// valid mode wins over the deprecated alias; anything invalid or missing fails
// closed to enforced.
func (s ExecSandboxConfig) EffectiveMode() SandboxMode {
	if strings.TrimSpace(string(s.Mode)) != "" {
		return s.Mode.Effective()
	}
	return SandboxModeFromLegacyEnabled(s.Enabled).Effective()
}

// ApplySandboxModeOverride validates and applies an explicit launch override
// (environment, flag, or desktop option), canonicalizing both the mode and the
// deprecated alias so old readers observe a consistent pair. The override
// supersedes any file pair, including a contradictory one.
func ApplySandboxModeOverride(execCfg *ExecConfig, raw string, source SandboxModeSource) (SandboxResolution, error) {
	if execCfg == nil {
		return SandboxResolution{}, fmt.Errorf("exec config is nil")
	}
	mode, err := ParseSandboxMode(raw)
	if err != nil {
		return SandboxResolution{}, err
	}
	execCfg.Sandbox.Mode = mode
	execCfg.Sandbox.Enabled = mode.LegacyEnabled()
	res := SandboxResolution{Mode: mode, Source: source}
	execCfg.Sandbox.Resolution = res
	return res, nil
}

// ResolveSandboxLaunch resolves and canonicalizes the process's sandbox mode
// once at startup from the already-loaded config and any explicit launch flag.
// The flag wins over MANIFOLD_SANDBOX_MODE (also applied centrally by Load),
// which wins over the YAML/legacy pair. The result is immutable for the process
// lifetime; callers must attach it to the root context and treat
// cfg.Exec.Sandbox as read-only afterwards.
func ResolveSandboxLaunch(cfg *Config, flagValue string) (SandboxResolution, error) {
	if cfg == nil {
		return SandboxResolution{}, fmt.Errorf("config is nil")
	}
	if raw := strings.TrimSpace(flagValue); raw != "" {
		return ApplySandboxModeOverride(&cfg.Exec, raw, SandboxSourceFlag)
	}
	if raw := strings.TrimSpace(os.Getenv(SandboxModeEnvVar)); raw != "" {
		return ApplySandboxModeOverride(&cfg.Exec, raw, SandboxSourceEnv)
	}
	if res := cfg.Exec.Sandbox.Resolution; res.Mode.Valid() {
		// Load already resolved the YAML/legacy layer.
		NormalizeSandboxMode(&cfg.Exec.Sandbox)
		return res, nil
	}
	if err := ValidateSandboxModePair(cfg.Exec.Sandbox); err != nil {
		return SandboxResolution{}, err
	}
	explicit := strings.TrimSpace(string(cfg.Exec.Sandbox.Mode)) != "" || cfg.Exec.Sandbox.Enabled != nil
	NormalizeSandboxMode(&cfg.Exec.Sandbox)
	res := SandboxResolution{Mode: cfg.Exec.Sandbox.EffectiveMode(), Source: SandboxSourceDefault}
	if explicit {
		res.Source = SandboxSourceConfig
	}
	cfg.Exec.Sandbox.Resolution = res
	return res, nil
}
