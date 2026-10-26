//go:build windows

package commandexec

import (
	"context"
	"path/filepath"
	"testing"

	"manifold/internal/config"
)

func TestPrepareWindowsUsesPolicyAndWorkspaceWithoutOSSandbox(t *testing.T) {
	t.Parallel()

	enabled := true
	networkEnabled := false
	workdir := t.TempDir()
	cfg := config.ExecConfig{
		CommandRules: []config.ExecCommandRule{{
			ID:       "allow-go",
			Decision: DecisionAllow,
			Pattern:  []string{"go"},
		}},
		Sandbox: config.ExecSandboxConfig{
			Enabled: &enabled,
			Network: config.ExecSandboxNetworkConfig{Enabled: &networkEnabled},
		},
	}

	prepared, err := Prepare(context.Background(), cfg, PrepareRequest{
		Command: "go",
		Args:    []string{"test", "./..."},
		Workdir: workdir,
		Context: ContextCLI,
	})
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}
	if prepared.Cleanup != nil {
		t.Cleanup(prepared.Cleanup)
	}
	if prepared.Decision != DecisionAllow || prepared.PolicyID != "allow-go" {
		t.Fatalf("Prepare() policy = (%q, %q), want (%q, %q)", prepared.Decision, prepared.PolicyID, DecisionAllow, "allow-go")
	}
	if prepared.Dir != workdir {
		t.Fatalf("Prepare() dir = %q, want %q", prepared.Dir, workdir)
	}
	if filepath.Base(prepared.ExecCommand) != "go.exe" {
		t.Fatalf("Prepare() executable = %q, want go.exe", prepared.ExecCommand)
	}
	if prepared.Sandboxed {
		t.Fatal("Prepare() reported OS-level sandboxing on Windows")
	}
}

func TestWrapSandboxWindowsAllowsCommandExecution(t *testing.T) {
	t.Parallel()

	enabled := true
	cfg := config.ExecConfig{Sandbox: config.ExecSandboxConfig{Enabled: &enabled}}
	args := []string{"test", "./..."}

	command, gotArgs, sandboxed, err := wrapSandbox(config.SandboxModeEnforced, cfg, t.TempDir(), `C:\Go\bin\go.exe`, args, nil, nil)
	if err != nil {
		t.Fatalf("wrapSandbox() error = %v", err)
	}
	if command != `C:\Go\bin\go.exe` {
		t.Fatalf("wrapSandbox() command = %q, want %q", command, `C:\Go\bin\go.exe`)
	}
	if len(gotArgs) != len(args) || gotArgs[0] != args[0] || gotArgs[1] != args[1] {
		t.Fatalf("wrapSandbox() args = %#v, want %#v", gotArgs, args)
	}
	if sandboxed {
		t.Fatal("wrapSandbox() reported OS-level sandboxing on Windows")
	}

	gotArgs[0] = "changed"
	if args[0] != "test" {
		t.Fatal("wrapSandbox() returned an alias of the caller's argument slice")
	}
}
