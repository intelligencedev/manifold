package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"manifold/internal/config"
)

// ResolvedPath is the outcome of mode-aware tool path resolution: Display is a
// useful path for results and messages; Full is the actual filesystem path.
type ResolvedPath struct {
	Display string
	Full    string
}

// ResolveToolPath resolves user-supplied tool path input against base for the
// effective sandbox mode (the more restrictive of ctx and configured).
//
//   - enforced/permissive (confined): reject absolute
//     paths and traversal, and keep the result inside base.
//   - off: trim surrounding whitespace but do not strip leading separators;
//     clean the input; if absolute, use it directly; otherwise join it to base
//     and clean the result, allowing .. to escape. Normal OS filesystem
//     semantics apply; no symlink containment is claimed.
//
// allowAbsoluteWithinBase preserves patchtool's historical confined behavior of
// accepting an absolute path that stays within base (mapped to its relative
// form); filetool strips leading separators before calling this resolver. It has no
// effect in off mode.
//
// It rejects empty input. Callers enforce file-vs-directory requirements.
func ResolveToolPath(ctx context.Context, configured config.SandboxMode, base, input string, allowAbsoluteWithinBase bool) (ResolvedPath, error) {
	if strings.TrimSpace(base) == "" {
		return ResolvedPath{}, errors.New("workdir is required")
	}
	absBase, err := filepath.Abs(base)
	if err != nil {
		return ResolvedPath{}, err
	}
	info, err := os.Stat(absBase)
	if err != nil {
		return ResolvedPath{}, fmt.Errorf("base directory unavailable: %w", err)
	}
	if !info.IsDir() {
		return ResolvedPath{}, errors.New("base directory is not a directory")
	}
	base = absBase
	mode := EffectiveSandboxMode(ctx, configured)
	if !mode.PathConfinementEnabled() {
		return resolveUnconfinedPath(base, input)
	}
	return resolveConfinedPath(base, input, allowAbsoluteWithinBase)
}

func resolveConfinedPath(base, input string, allowAbsoluteWithinBase bool) (ResolvedPath, error) {
	cleaned := strings.TrimSpace(input)
	if cleaned == "" {
		return ResolvedPath{}, errors.New("empty path")
	}
	if allowAbsoluteWithinBase {
		if filepath.IsAbs(cleaned) {
			abs := filepath.Clean(cleaned)
			rel, err := filepath.Rel(base, abs)
			if err != nil {
				return ResolvedPath{}, fmt.Errorf("path %s outside workdir", input)
			}
			if strings.HasPrefix(rel, "..") || rel == "." && abs != filepath.Clean(base) {
				return ResolvedPath{}, fmt.Errorf("path %s escapes workdir", input)
			}
			if rel == "." {
				return ResolvedPath{}, fmt.Errorf("path resolves to workdir root")
			}
			cleaned = rel
		}
	}
	cleaned = strings.TrimPrefix(cleaned, "./")
	cleaned = strings.TrimPrefix(cleaned, ".\\")
	if cleaned == "" {
		return ResolvedPath{}, errors.New("empty path")
	}
	candidate := cleaned
	if !strings.HasPrefix(candidate, ".") && !strings.ContainsAny(candidate, `/\`) {
		candidate = "./" + candidate
	}
	rel, err := SanitizeArg(base, candidate)
	if err != nil {
		return ResolvedPath{}, err
	}
	if rel == "" {
		return ResolvedPath{}, errors.New("invalid path")
	}
	cleanRel := filepath.Clean(rel)
	full := filepath.Join(base, cleanRel)
	// Display keeps SanitizeArg's form (filetool results historically echo the
	// sanitized input verbatim); callers that want a cleaned key apply
	// filepath.Clean themselves.
	return ResolvedPath{Display: filepath.ToSlash(rel), Full: full}, nil
}

func resolveUnconfinedPath(base, input string) (ResolvedPath, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return ResolvedPath{}, errors.New("empty path")
	}
	if strings.TrimSpace(base) == "" {
		return ResolvedPath{}, errors.New("workdir is required")
	}
	cleaned := filepath.Clean(trimmed)
	if filepath.IsAbs(cleaned) {
		if cleaned == string(filepath.Separator) || cleaned == filepath.VolumeName(cleaned)+string(filepath.Separator) {
			return ResolvedPath{}, fmt.Errorf("path %q resolves to a filesystem root", input)
		}
		return ResolvedPath{Display: filepath.ToSlash(cleaned), Full: cleaned}, nil
	}
	full := filepath.Clean(filepath.Join(base, cleaned))
	if filepath.Dir(full) == full {
		return ResolvedPath{}, fmt.Errorf("path %q resolves to a filesystem root", input)
	}
	return ResolvedPath{Display: filepath.ToSlash(full), Full: full}, nil
}
