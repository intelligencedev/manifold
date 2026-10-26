//go:build windows

package commandexec

import "manifold/internal/config"

// wrapSandbox currently has no Windows OS-level sandbox implementation.
// Command policy, binary validation, workspace selection, and path-like argument
// sanitization have already run before this function is called, so execute the
// approved command in that constrained working directory and report it as
// unsandboxed. Every mode behaves the same here because there is no OS wrapper
// to enable; the enforced profile tests still assert command/path policy.
func wrapSandbox(_ config.SandboxMode, _ config.ExecConfig, _ string, resolvedCommand string, args, _ []string, _ *sandboxNetwork) (string, []string, bool, error) {
	return resolvedCommand, append([]string(nil), args...), false, nil
}

func boolDefault(value *bool, fallback bool) bool {
	if value == nil {
		return fallback
	}
	return *value
}
