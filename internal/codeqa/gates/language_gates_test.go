package gates

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/codeqa"
)

func writeGateTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	return dir
}

func TestLanguageGates(t *testing.T) {
	t.Parallel()
	dir := writeGateTree(t, map[string]string{
		"app.ts": "", "page.html": "", "style.css": "", "main.py": "", "test_main.py": "",
		"tsconfig.json": "{}", "package.json": `{"scripts":{"test":"vitest"}}`,
		"node_modules/lib/index.js": "", "dist/app.js": "", ".venv/site.py": "",
	})
	empty := t.TempDir()
	for _, tc := range []struct {
		name    string
		gate    Gate
		command string
		args    []string
		skips   bool
	}{
		{"prettier_check", NewPrettierCheckGate(), "npx", []string{"--no-install", "prettier", "--check", "app.ts", "page.html", "style.css"}, true},
		{"eslint", NewESLintGate(), "npx", []string{"--no-install", "eslint", "app.ts"}, true},
		{"tsc", NewTypeScriptCheckGate(), "npx", []string{"--no-install", "tsc", "--noEmit"}, true},
		{"npm_test", NewNPMTestGate(), "npm", []string{"test", "--silent"}, true},
		{"stylelint", NewStylelintGate(), "npx", []string{"--no-install", "stylelint", "style.css"}, true},
		{"html_validate", NewHTMLValidateGate(), "npx", []string{"--no-install", "html-validate", "page.html"}, true},
		{"ruff_format", NewPythonRuffFormatGate(), "ruff", []string{"format", "--check", "main.py", "test_main.py"}, true},
		{"ruff_check", NewPythonRuffCheckGate(), "ruff", []string{"check", "main.py", "test_main.py"}, true},
		{"pytest", NewPythonPytestGate(), "pytest", []string{"-q"}, true},
		{"cargo_fmt", NewCargoFmtGate(), "cargo", []string{"fmt", "--", "--check"}, false},
		{"clippy", NewCargoClippyGate(), "cargo", []string{"clippy", "--quiet", "--all-targets", "--", "-D", "warnings"}, false},
		{"cargo_build", NewCargoBuildGate(), "cargo", []string{"build", "--quiet"}, false},
		{"cargo_test", NewCargoTestGate(), "cargo", []string{"test", "--quiet"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.name, tc.gate.Name())
			ok := true
			var runErr error
			runner := fakeRunner{run: func(_ context.Context, got string, req codeqa.CommandRequest) (codeqa.CommandResult, error) {
				require.Equal(t, dir, got)
				require.Equal(t, tc.command, req.Command)
				require.Equal(t, tc.args, req.Args)
				require.Positive(t, req.Timeout)
				return codeqa.CommandResult{OK: ok, Stderr: "output", DurationMs: 7}, runErr
			}}
			for _, ok = range []bool{true, false} {
				result, err := tc.gate.Run(t.Context(), dir, runner)
				require.NoError(t, err)
				require.Equal(t, codeqa.GateResult{Name: tc.name, OK: ok, Stderr: "output", DurationMs: 7}, result)
			}
			runErr = context.Canceled
			_, err := tc.gate.Run(t.Context(), dir, runner)
			require.ErrorIs(t, err, context.Canceled)

			// A missing tool is a failed check, never a silent pass.
			missing := fakeRunner{lookPath: func(string) (string, error) { return "", errors.New("not installed") }}
			result, err := tc.gate.Run(t.Context(), dir, missing)
			require.NoError(t, err)
			require.Equal(t, codeqa.GateResult{Name: tc.name, Stderr: "not installed"}, result)

			if tc.skips {
				result, err = tc.gate.Run(t.Context(), empty, fakeRunner{})
				require.NoError(t, err)
				require.True(t, result.OK)
				require.True(t, result.Skipped)
			}
		})
	}
}

func TestPytestRunsOnlyForPythonTests(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		files map[string]string
		want  bool
	}{
		"prefixed file":            {map[string]string{"pkg/test_a.py": ""}, true},
		"suffixed file":            {map[string]string{"pkg/a_test.py": ""}, true},
		"python in tests":          {map[string]string{"tests/unit/checks.py": ""}, true},
		"tests in another tongue":  {map[string]string{"tests/app_test.go": "", "main.py": ""}, false},
		"only vendored tests":      {map[string]string{"node_modules/gyp/test_a.py": "", "main.py": ""}, false},
		"vendored python in tests": {map[string]string{"tests/node_modules/gyp/a.py": ""}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, hasPythonTests(writeGateTree(t, tc.files)))
		})
	}
}
