package config

import (
	"os"
	"path/filepath"
	"testing"
)

func boolVal(v bool) *bool { return &v }

func TestSandboxModeParsing(t *testing.T) {
	for _, value := range []string{"enforced", "permissive", "off", "Enforced", " OFF ", " Permissive"} {
		if _, err := ParseSandboxMode(value); err != nil {
			t.Fatalf("ParseSandboxMode(%q) unexpected error: %v", value, err)
		}
	}
	for _, value := range []string{"", "  ", "disabled", "true", "sandbox"} {
		if _, err := ParseSandboxMode(value); err == nil {
			t.Fatalf("ParseSandboxMode(%q) expected error", value)
		}
	}
}

func TestSandboxModeDefaultsAndLegacyMapping(t *testing.T) {
	cases := []struct {
		name    string
		mode    SandboxMode
		enabled *bool
		want    SandboxMode
	}{
		{"nothing set", "", nil, SandboxModeEnforced},
		{"enabled true", "", boolVal(true), SandboxModeEnforced},
		{"enabled false maps to permissive not off", "", boolVal(false), SandboxModePermissive},
		{"explicit enforced", SandboxModeEnforced, nil, SandboxModeEnforced},
		{"explicit permissive", SandboxModePermissive, nil, SandboxModePermissive},
		{"explicit off", SandboxModeOff, nil, SandboxModeOff},
		{"explicit mode wins over alias", SandboxModeOff, boolVal(false), SandboxModeOff},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := ExecSandboxConfig{Mode: tc.mode, Enabled: tc.enabled}
			if err := ValidateSandboxModePair(s); err != nil {
				t.Fatal(err)
			}
			NormalizeSandboxMode(&s)
			if got := s.EffectiveMode(); got != tc.want {
				t.Fatalf("EffectiveMode = %q, want %q", got, tc.want)
			}
			// Canonical Enabled derivation: true only for enforced.
			wantEnabled := tc.want == SandboxModeEnforced
			if s.Enabled == nil || *s.Enabled != wantEnabled {
				t.Fatalf("canonical Enabled = %v, want %v", s.Enabled, wantEnabled)
			}
		})
	}
}

func TestExplicitSandboxModeWinsOverEveryLegacyAlias(t *testing.T) {
	for _, mode := range []SandboxMode{SandboxModeEnforced, SandboxModePermissive, SandboxModeOff} {
		for _, enabled := range []*bool{nil, boolVal(true), boolVal(false)} {
			cfg := ExecSandboxConfig{Mode: mode, Enabled: enabled}
			if err := ValidateSandboxModePair(cfg); err != nil {
				t.Fatal(err)
			}
			NormalizeSandboxMode(&cfg)
			if cfg.Mode != mode || *cfg.Enabled != (mode == SandboxModeEnforced) {
				t.Fatalf("unexpected canonical config: %+v", cfg)
			}
		}
	}
}

func TestSandboxModeInvalidFailsClosed(t *testing.T) {
	s := ExecSandboxConfig{Mode: "bogus", Enabled: boolVal(false)}
	if err := ValidateSandboxModePair(s); err == nil {
		t.Fatal("expected error for invalid mode")
	}
	if got := s.EffectiveMode(); got != SandboxModeEnforced {
		t.Fatalf("EffectiveMode for invalid value = %q, want enforced", got)
	}
	if got := SandboxMode("bogus").Effective(); got != SandboxModeEnforced {
		t.Fatalf("Effective for invalid value = %q, want enforced", got)
	}
}

func TestSandboxModePredicates(t *testing.T) {
	if !SandboxModeEnforced.OSSandboxEnabled() || !SandboxModeEnforced.PathConfinementEnabled() || SandboxModeEnforced.InheritParentEnv() {
		t.Fatal("enforced predicates wrong")
	}
	if SandboxModePermissive.OSSandboxEnabled() || !SandboxModePermissive.PathConfinementEnabled() || SandboxModePermissive.InheritParentEnv() {
		t.Fatal("permissive predicates wrong")
	}
	if SandboxModeOff.OSSandboxEnabled() || SandboxModeOff.PathConfinementEnabled() || !SandboxModeOff.InheritParentEnv() {
		t.Fatal("off predicates wrong")
	}
}

func TestMoreRestrictiveOrdering(t *testing.T) {
	cases := []struct {
		a, b, want SandboxMode
	}{
		{SandboxModeOff, SandboxModeEnforced, SandboxModeEnforced},
		{SandboxModeEnforced, SandboxModeOff, SandboxModeEnforced},
		{SandboxModeOff, SandboxModePermissive, SandboxModePermissive},
		{SandboxModePermissive, SandboxModeOff, SandboxModePermissive},
		{SandboxModePermissive, SandboxModeEnforced, SandboxModeEnforced},
		{SandboxModeEnforced, SandboxModePermissive, SandboxModeEnforced},
		{SandboxModeOff, SandboxModeOff, SandboxModeOff},
		{SandboxMode("garbage"), SandboxModeOff, SandboxModeEnforced},
	}
	for _, tc := range cases {
		if got := MoreRestrictive(tc.a, tc.b); got != tc.want {
			t.Fatalf("MoreRestrictive(%q, %q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestApplySandboxModeOverride(t *testing.T) {
	execCfg := ExecConfig{Sandbox: ExecSandboxConfig{Mode: "off", Enabled: boolVal(false)}}
	res, err := ApplySandboxModeOverride(&execCfg, "enforced", SandboxSourceFlag)
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != SandboxModeEnforced || res.Source != SandboxSourceFlag {
		t.Fatalf("resolution = %+v", res)
	}
	if execCfg.Sandbox.EffectiveMode() != SandboxModeEnforced {
		t.Fatal("override did not apply")
	}
	if execCfg.Sandbox.Enabled == nil || !*execCfg.Sandbox.Enabled {
		t.Fatal("override did not canonicalize legacy alias")
	}

	if _, err := ApplySandboxModeOverride(&execCfg, "nonsense", SandboxSourceEnv); err == nil {
		t.Fatal("expected error for invalid override value")
	}
	if execCfg.Sandbox.EffectiveMode() != SandboxModeEnforced {
		t.Fatal("invalid override must not change the mode")
	}
}

func TestResolveSandboxLaunchPrecedence(t *testing.T) {
	t.Setenv(SandboxModeEnvVar, "")
	cfg := &Config{}
	cfg.Exec.Sandbox.Mode = "off"
	cfg.Exec.Sandbox.Enabled = boolVal(false)

	// Env beats YAML.
	t.Setenv(SandboxModeEnvVar, "permissive")
	res, err := ResolveSandboxLaunch(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != SandboxModePermissive || res.Source != SandboxSourceEnv {
		t.Fatalf("env resolution = %+v, want permissive/env", res)
	}

	// Flag beats env.
	res, err = ResolveSandboxLaunch(cfg, "enforced")
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != SandboxModeEnforced || res.Source != SandboxSourceFlag {
		t.Fatalf("flag resolution = %+v, want enforced/flag", res)
	}

	// Invalid flag value fails startup; no warning-and-continue.
	if _, err := ResolveSandboxLaunch(cfg, "bogus"); err == nil {
		t.Fatal("expected error for invalid flag value")
	}

	// With no env/flag, the YAML/legacy pair is used.
	t.Setenv(SandboxModeEnvVar, "  ")
	cfg = &Config{}
	cfg.Exec.Sandbox.Mode = "off"
	res, err = ResolveSandboxLaunch(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != SandboxModeOff || res.Source != SandboxSourceConfig {
		t.Fatalf("yaml resolution = %+v, want off/config", res)
	}

	// Nothing set: enforced from default.
	cfg = &Config{}
	res, err = ResolveSandboxLaunch(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != SandboxModeEnforced || res.Source != SandboxSourceDefault {
		t.Fatalf("default resolution = %+v, want enforced/default", res)
	}
}

func TestResolveSandboxLaunchEnvWinsOverContradictoryFilePair(t *testing.T) {
	t.Setenv(SandboxModeEnvVar, "enforced")
	cfg := &Config{}
	// Contradictory pair that validation would reject without an override.
	cfg.Exec.Sandbox.Mode = "permissive"
	cfg.Exec.Sandbox.Enabled = boolVal(true)
	res, err := ResolveSandboxLaunch(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != SandboxModeEnforced {
		t.Fatalf("override resolution = %+v, want enforced", res)
	}
}

func TestApplyExecDefaultsNormalizesSandbox(t *testing.T) {
	execCfg := ExecConfig{}
	ApplyExecDefaults(&execCfg)
	if execCfg.Sandbox.EffectiveMode() != SandboxModeEnforced {
		t.Fatal("default mode must be enforced")
	}
	if execCfg.Sandbox.Enabled == nil || !*execCfg.Sandbox.Enabled {
		t.Fatal("default canonical Enabled must be true")
	}

	execCfg = ExecConfig{Sandbox: ExecSandboxConfig{Enabled: boolVal(false)}}
	ApplyExecDefaults(&execCfg)
	if execCfg.Sandbox.EffectiveMode() != SandboxModePermissive {
		t.Fatal("enabled:false must map to permissive")
	}
}

func TestLoadSandboxLaunchPrecedence(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	path := filepath.Join(dir, "config.yaml")
	t.Setenv(EnvConfigPath, path)
	cases := []struct {
		name, yaml, env, flag string
		want                  SandboxMode
		source                SandboxModeSource
		invalid               bool
	}{
		{name: "default", want: SandboxModeEnforced, source: SandboxSourceDefault},
		{name: "legacy false", yaml: "enabled: false", want: SandboxModePermissive, source: SandboxSourceConfig},
		{name: "explicit off", yaml: "mode: off\n    enabled: true", want: SandboxModeOff, source: SandboxSourceConfig},
		{name: "env", yaml: "mode: enforced", env: "off", want: SandboxModeOff, source: SandboxSourceEnv},
		{name: "flag", yaml: "mode: enforced", env: "permissive", flag: "off", want: SandboxModeOff, source: SandboxSourceFlag},
		{name: "flag beats invalid env", env: "invalid", flag: "off", want: SandboxModeOff, source: SandboxSourceFlag},
		{name: "flag beats invalid yaml", yaml: "mode: invalid", flag: "permissive", want: SandboxModePermissive, source: SandboxSourceFlag},
		{name: "invalid yaml", yaml: "mode: invalid", invalid: true},
		{name: "invalid env", env: "invalid", invalid: true},
		{name: "invalid flag", flag: "invalid", invalid: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(SandboxModeEnvVar, tc.env)
			content := "workdir: .\n"
			if tc.yaml != "" {
				content += "exec:\n  sandbox:\n    " + tc.yaml + "\n"
			}
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadWithSandboxMode(tc.flag)
			if tc.invalid {
				if err == nil {
					t.Fatal("expected invalid mode rejection")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Exec.Sandbox.Mode != tc.want || cfg.Exec.Sandbox.Resolution.Source != tc.source {
				t.Fatalf("resolution = %+v", cfg.Exec.Sandbox.Resolution)
			}
			if *cfg.Exec.Sandbox.Enabled != (tc.want == SandboxModeEnforced) {
				t.Fatal("incorrect derived alias")
			}
		})
	}
}

func TestValidateAbsoluteCommandRule(t *testing.T) {
	cfg := Config{Exec: ExecConfig{CommandRules: []ExecCommandRule{{Decision: "allow", Pattern: []string{filepath.Join(t.TempDir(), "external")}}}}}
	if err := validateConfigExec(&cfg); err != nil {
		t.Fatal(err)
	}
}
