package mass

import (
	"fmt"

	"manifold/internal/warpp"
)

// Diagnostic reuses the WARPP diagnostic shape so tooling renders MASS
// workflow validation errors the same way as workflow documents.
type Diagnostic = warpp.Diagnostic

// Severity values are shared with warpp.
const (
	SeverityError   = warpp.SeverityError
	SeverityWarning = warpp.SeverityWarning
)

// HasErrors reports whether any diagnostic is fatal.
func HasErrors(diags []Diagnostic) bool { return warpp.HasErrors(diags) }

// errf builds a fatal diagnostic.
func errf(code, path, format string, args ...any) Diagnostic {
	return Diagnostic{Severity: SeverityError, Code: code, Path: path, Message: fmt.Sprintf(format, args...)}
}

// warnf builds an advisory diagnostic.
func warnf(code, path, format string, args ...any) Diagnostic {
	return Diagnostic{Severity: SeverityWarning, Code: code, Path: path, Message: fmt.Sprintf(format, args...)}
}

// diagString renders one diagnostic for error text.
func diagString(d Diagnostic) string {
	if d.Path == "" {
		return fmt.Sprintf("[%s] %s", d.Code, d.Message)
	}
	return fmt.Sprintf("[%s] %s: %s", d.Code, d.Path, d.Message)
}
