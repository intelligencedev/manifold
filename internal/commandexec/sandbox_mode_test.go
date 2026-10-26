package commandexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/sandbox"
)

func offModeExecConfig(rules ...config.ExecCommandRule) config.ExecConfig {
	cfg := testExecConfig(rules...)
	cfg.Sandbox.Mode = config.SandboxModeOff
	config.ApplyExecDefaults(&cfg)
	return cfg
}

func TestPrepareOffModeAcceptsOutsidePathsAndInheritsParentEnv(t *testing.T) {
	// Not parallel: t.Setenv mutates process state.
	if runtime.GOOS == "windows" {
		t.Skip("path semantics test is Unix-oriented")
	}
	if _, err := lookPath("python3", securePath()); err != nil {
		t.Skipf("python3 not available: %v", err)
	}

	outside := filepath.Join(t.TempDir(), "outside.txt")
	t.Setenv("MANIFOLD_OFF_MODE_MARKER", "1")

	cfg := offModeExecConfig(config.ExecCommandRule{ID: "allow-python3", Decision: DecisionAllow, Pattern: []string{"python3"}})
	prepared, err := Prepare(context.Background(), cfg, PrepareRequest{
		Command: "python3",
		Args:    []string{"-c", "open(" + strconv.Quote(outside) + ",'w').write('ok')", outside},
		Workdir: t.TempDir(),
		Context: ContextCLI,
	})
	if err != nil {
		t.Fatalf("Prepare in off mode: %v", err)
	}
	if prepared.Cleanup != nil {
		t.Cleanup(prepared.Cleanup)
	}
	if prepared.Sandboxed {
		t.Fatal("off mode must not report OS-level sandboxing")
	}
	if prepared.SandboxMode != config.SandboxModeOff {
		t.Fatalf("SandboxMode = %q, want off", prepared.SandboxMode)
	}
	// off inherits the real parent environment: the marker must reach the child.
	found := false
	for _, kv := range prepared.Env {
		if kv == "MANIFOLD_OFF_MODE_MARKER=1" {
			found = true
		}
	}
	if !found {
		t.Fatal("off mode must inherit the parent environment")
	}
	// The absolute outside path argument must survive untouched (no rebase).
	if len(prepared.Args) == 0 || prepared.Args[len(prepared.Args)-1] != outside {
		t.Fatalf("absolute arg was rewritten: %v", prepared.Args)
	}

	if err := os.Remove(outside); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestPrepareConfinedModesRejectOutsidePaths(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("path semantics test is Unix-oriented")
	}
	outside := "/tmp/manifold-outside-arg.txt"

	for _, mode := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive} {
		cfg := testExecConfig(config.ExecCommandRule{ID: "allow-echo", Decision: DecisionAllow, Pattern: []string{"echo"}})
		cfg.Sandbox.Mode = mode
		config.ApplyExecDefaults(&cfg)
		_, err := Prepare(context.Background(), cfg, PrepareRequest{
			Command: "echo",
			Args:    []string{outside},
			Workdir: t.TempDir(),
			Context: ContextCLI,
		})
		if err == nil {
			t.Fatalf("mode %s: expected outside path %s to be rejected", mode, outside)
		}
		if !strings.Contains(err.Error(), "absolute paths not allowed") && !strings.Contains(err.Error(), "escape") {
			t.Fatalf("mode %s: expected a path-confinement rejection, got %v", mode, err)
		}
	}
}

func TestPrepareOffModeRejectsAbsoluteBinaryWithoutExplicitRule(t *testing.T) {
	t.Parallel()
	cfg := offModeExecConfig()
	_, err := Prepare(context.Background(), cfg, PrepareRequest{
		Command: "/bin/echo",
		Workdir: t.TempDir(),
		Context: ContextCLI,
	})
	var policyErr *PolicyError
	if err == nil || !errors.As(err, &policyErr) {
		t.Fatalf("expected policy error for absolute binary without a rule, got %v", err)
	}
}

func TestPrepareAllowedDomainsRequiresEnforced(t *testing.T) {
	t.Parallel()
	for _, mode := range []config.SandboxMode{config.SandboxModePermissive, config.SandboxModeOff} {
		cfg := offModeExecConfig(config.ExecCommandRule{ID: "allow-echo", Decision: DecisionAllow, Pattern: []string{"echo"}})
		cfg.Sandbox.Mode = mode
		cfg.Sandbox.Network.Enabled = boolPtrForTest(true)
		cfg.Sandbox.Network.AllowedDomains = []string{"example.com"}
		_, err := Prepare(context.Background(), cfg, PrepareRequest{Command: "echo hi", Workdir: t.TempDir(), Context: ContextCLI})
		var policyErr *PolicyError
		if err == nil || !errors.As(err, &policyErr) || !strings.Contains(policyErr.Error(), "allowedDomains requires exec.sandbox.mode=enforced") {
			t.Fatalf("mode %s: expected allowedDomains denial, got %v", mode, err)
		}
	}
}

func TestPrepareAbsoluteExecutableAllowedByExplicitRule(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("absolute executable rule test is Unix-oriented")
	}
	if _, err := os.Stat("/bin/echo"); err != nil {
		t.Skip("/bin/echo not available")
	}
	for _, mode := range []config.SandboxMode{config.SandboxModeOff} {
		cfg := testExecConfig(config.ExecCommandRule{ID: "allow-echo-abs", Decision: DecisionAllow, Pattern: []string{"/bin/echo"}})
		cfg.Sandbox.Mode = mode
		config.ApplyExecDefaults(&cfg)
		prepared, err := Prepare(context.Background(), cfg, PrepareRequest{
			Command: "/bin/echo",
			Workdir: t.TempDir(),
			Context: ContextCLI,
		})
		if err != nil {
			t.Fatalf("mode %s: Prepare with explicit absolute rule: %v", mode, err)
		}
		if prepared.Cleanup != nil {
			t.Cleanup(prepared.Cleanup)
		}
		// The resolved command is the last thing before the user args; enforced
		// wraps everything in sandbox-exec, so look at both command and args.
		resolvedInCommand := filepath.Base(prepared.ExecCommand) == "echo"
		resolvedInArgs := false
		for _, arg := range prepared.ExecArgs {
			if arg == "/bin/echo" {
				resolvedInArgs = true
			}
		}
		if !resolvedInCommand && !resolvedInArgs {
			t.Fatalf("mode %s: resolved /bin/echo missing from launch (command=%q args=%q)", mode, prepared.ExecCommand, prepared.ExecArgs)
		}
	}
}

func TestOffModeCommandPathResolvesAgainstBase(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	script := filepath.Join(base, "hello.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := offModeExecConfig(config.ExecCommandRule{ID: "allow-hello", Decision: DecisionAllow, Pattern: []string{"./hello.sh"}})
	prepared, err := Prepare(context.Background(), cfg, PrepareRequest{
		Command: "./hello.sh",
		Workdir: base,
		Context: ContextCLI,
	})
	if err != nil {
		t.Fatalf("Prepare relative command path in off mode: %v", err)
	}
	if prepared.Cleanup != nil {
		t.Cleanup(prepared.Cleanup)
	}
	if prepared.ExecCommand != script {
		t.Fatalf("ExecCommand = %q, want %q", prepared.ExecCommand, script)
	}
}

func TestEffectiveSandboxModeFoldsProcessContextAndConfig(t *testing.T) {
	t.Parallel()
	// No process mode, no context: fails closed to enforced.
	if got := sandbox.EffectiveSandboxMode(context.Background(), ""); got != config.SandboxModeEnforced {
		t.Fatalf("empty mode resolved to %q, want enforced", got)
	}
	// Context only tightens: off context + enforced config stays enforced.
	ctx := sandbox.WithSandboxMode(context.Background(), config.SandboxModeOff)
	if got := sandbox.EffectiveSandboxMode(ctx, config.SandboxModeEnforced); got != config.SandboxModeEnforced {
		t.Fatalf("context must not loosen: got %q", got)
	}
	// Config alone selects the mode.
	if got := sandbox.EffectiveSandboxMode(context.Background(), config.SandboxModePermissive); got != config.SandboxModePermissive {
		t.Fatalf("configured permissive resolved to %q", got)
	}
}

func boolPtrForTest(v bool) *bool { return &v }

func TestPrepareOffModeExecutesExternalBinaryWithParentEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable fixture")
	}
	outside := t.TempDir()
	base := t.TempDir()
	script := filepath.Join(outside, "external")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' \"$HOME\" \"$PATH\" \"$MANIFOLD_OFF_TEST\" \"$1\" \"$2\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", outside)
	t.Setenv("HOME", outside)
	t.Setenv("MANIFOLD_OFF_TEST", "inherited")
	cfg := offModeExecConfig(config.ExecCommandRule{ID: "external", Decision: DecisionAllow, Pattern: []string{script}})
	prepared, err := Prepare(context.Background(), cfg, PrepareRequest{Command: script, Args: []string{filepath.Join(outside, "file"), "../outside"}, Workdir: base, Context: ContextCLI})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Cleanup != nil {
		defer prepared.Cleanup()
	}
	cmd := exec.Command(prepared.ExecCommand, prepared.ExecArgs...)
	cmd.Dir, cmd.Env = prepared.Dir, prepared.Env
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{outside, outside, "inherited", filepath.Join(outside, "file"), "../outside", ""}, "\n")
	if string(out) != want {
		t.Fatalf("child output %q, want %q", out, want)
	}
	if prepared.Sandboxed || prepared.SandboxMode != config.SandboxModeOff {
		t.Fatal("incorrect sandbox metadata")
	}
	if _, err := os.Stat(filepath.Join(base, ".cache")); !os.IsNotExist(err) {
		t.Fatal("off must not create synthetic cache")
	}
	if got, err := LookPathWithMode(context.Background(), "external", config.SandboxModeOff); err != nil || got != script {
		t.Fatalf("lookup = %q, %v", got, err)
	}
}

func TestOffModeKeepsCommandAuthorization(t *testing.T) {
	t.Parallel()
	command := filepath.Join(t.TempDir(), "external")
	cases := []struct {
		name     string
		rules    []config.ExecCommandRule
		blocks   []string
		approval bool
	}{
		{name: "unmatched"},
		{name: "deny", rules: []config.ExecCommandRule{{Decision: DecisionDeny, Pattern: []string{command}}}},
		{name: "ask", rules: []config.ExecCommandRule{{Decision: DecisionAsk, Pattern: []string{command}}}, approval: true},
		{name: "blocked basename", rules: []config.ExecCommandRule{{Decision: DecisionAllow, Pattern: []string{command}}}, blocks: []string{"external"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := offModeExecConfig(tc.rules...)
			cfg.BlockBinaries = tc.blocks
			_, err := Prepare(context.Background(), cfg, PrepareRequest{Command: command, Workdir: t.TempDir(), Context: ContextCLI})
			var policyErr *PolicyError
			if !errors.As(err, &policyErr) {
				t.Fatalf("expected policy error: %v", err)
			}
			if tc.approval && !policyErr.RequiresApproval {
				t.Fatalf("ask must require approval: %v", err)
			}
		})
	}
}

func TestCommandRulePathsMatchExactlyAndBasenamesStillMatch(t *testing.T) {
	t.Parallel()
	cases := []struct {
		argv, pattern string
		want          bool
	}{
		{"/one/external", "/one/./external", true},
		{"/two/external", "/one/external", false},
		{"/one/external", "external", true},
		{"./external", "external", true},
	}
	for _, tc := range cases {
		if got := prefixMatch([]string{tc.argv}, []string{tc.pattern}); got != tc.want {
			t.Fatalf("match %q %q = %v", tc.argv, tc.pattern, got)
		}
	}
}

func TestConfinedModesRejectExplicitExternalBinary(t *testing.T) {
	t.Parallel()
	command := filepath.Join(t.TempDir(), "external")
	for _, mode := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive} {
		cfg := testExecConfig(config.ExecCommandRule{Decision: DecisionAllow, Pattern: []string{command}})
		cfg.Sandbox.Mode = mode
		if _, err := Prepare(context.Background(), cfg, PrepareRequest{Command: command, Workdir: t.TempDir(), Context: ContextCLI}); err == nil {
			t.Fatalf("%s allowed outside executable", mode)
		}
	}
}

func TestDomainAllowlistRejectedEvenWhenNetworkToggleDisabled(t *testing.T) {
	t.Parallel()
	for _, mode := range []config.SandboxMode{config.SandboxModePermissive, config.SandboxModeOff} {
		cfg := offModeExecConfig()
		cfg.Sandbox.Network.Enabled = boolPtrForTest(false)
		cfg.Sandbox.Network.AllowedDomains = []string{"example.com"}
		_, _, err := prepareSandboxNetwork(mode, cfg, t.TempDir(), nil)
		if err == nil {
			t.Fatalf("%s silently ignored domain allowlist", mode)
		}
	}
}
