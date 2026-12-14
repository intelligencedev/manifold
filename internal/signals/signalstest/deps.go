package signalstest

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// Deps returns the import paths of the packages that pkg depends on, pkg
// itself included, leaving out the standard library. Test-only imports are
// not listed. pkg is an import path or a path relative to the directory of
// the running test. The test is skipped when the go tool is not available.
//
// A producer uses it to prove that taking a recorder brought in no adapter:
//
//	for _, dep := range signalstest.Deps(t, ".") {
//		assert.NotContains(t, dep, "go.opentelemetry.io/otel/exporters")
//	}
func Deps(tb testing.TB, pkg string) []string {
	tb.Helper()
	goTool, err := exec.LookPath("go")
	if err != nil {
		tb.Skip("the go tool is not available")
	}
	cmd := exec.Command(goTool, "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", pkg)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			tb.Fatalf("go list -deps %s: %v\n%s", pkg, err, exit.Stderr)
		}
		tb.Fatalf("go list -deps %s: %v", pkg, err)
	}
	return strings.Fields(string(out))
}
