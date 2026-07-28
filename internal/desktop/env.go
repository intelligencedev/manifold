package desktop

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// EnrichProcessPATH merges the user's login-shell PATH into the current process
// PATH. A Finder-launched macOS app inherits only a minimal PATH, so tools such
// as `docker` and `npx` that MCP servers exec are otherwise unreachable. This is
// best-effort: any failure leaves the existing PATH untouched and returns nil.
func EnrichProcessPATH() error {
	if runtime.GOOS == "windows" {
		return nil
	}
	resolved := resolveLoginShellPATH()
	if strings.TrimSpace(resolved) == "" {
		return nil
	}
	merged := mergePATH(os.Getenv("PATH"), resolved)
	if merged == "" {
		return nil
	}
	return os.Setenv("PATH", merged)
}

// resolveLoginShellPATH runs the user's login shell once to read the PATH the
// user actually gets in a terminal. Returns "" on any error.
func resolveLoginShellPATH() string {
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" {
		shell = "/bin/zsh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// -l login shell, -i interactive so ~/.zshrc / ~/.bashrc contribute; print
	// the resolved PATH with a stable marker we can extract from any banner noise.
	cmd := exec.CommandContext(ctx, shell, "-lic", `printf '__MANIFOLD_PATH__%s__END__' "$PATH"`)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return extractMarkedPATH(string(out))
}

func extractMarkedPATH(output string) string {
	const start, end = "__MANIFOLD_PATH__", "__END__"
	i := strings.Index(output, start)
	if i < 0 {
		return ""
	}
	rest := output[i+len(start):]
	j := strings.Index(rest, end)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:j])
}

// mergePATH returns resolved entries first, then current entries, de-duplicated
// and with empty segments removed.
func mergePATH(current, resolved string) string {
	sep := string(os.PathListSeparator)
	seen := make(map[string]struct{})
	var merged []string
	for _, group := range []string{resolved, current} {
		for _, entry := range strings.Split(group, sep) {
			if entry == "" {
				continue
			}
			if _, dup := seen[entry]; dup {
				continue
			}
			seen[entry] = struct{}{}
			merged = append(merged, entry)
		}
	}
	return strings.Join(merged, sep)
}
