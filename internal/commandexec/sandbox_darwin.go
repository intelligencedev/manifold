//go:build darwin

package commandexec

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"manifold/internal/config"
)

var macOSSandboxExecPath = "/usr/bin/sandbox-exec"

func wrapSandbox(mode config.SandboxMode, cfg config.ExecConfig, workdir, resolvedCommand string, args, env []string, network *sandboxNetwork) (string, []string, bool, error) {
	if !mode.OSSandboxEnabled() {
		return resolvedCommand, append([]string(nil), args...), false, nil
	}
	sandboxExec := macOSSandboxExecPath
	if _, err := os.Stat(sandboxExec); err != nil {
		if network != nil && network.mode == networkModeDomainLimited {
			return "", nil, false, policyDeny("sandbox-exec is required for domain-limited network egress", "", false)
		}
		return "", nil, false, policyDeny("sandbox-exec is required but unavailable", "", false)
	}
	profile, err := macOSSandboxProfile(cfg, workdir, resolvedCommand, network)
	if err != nil {
		return "", nil, false, err
	}
	wrappedArgs := []string{"-p", profile, "--", resolvedCommand}
	wrappedArgs = append(wrappedArgs, args...)
	return sandboxExec, wrappedArgs, true, nil
}

func macOSSandboxProfile(cfg config.ExecConfig, workdir, resolvedCommand string, network *sandboxNetwork) (string, error) {
	workspacePaths := []string{workdir}
	if realWorkdir, err := filepath.EvalSymlinks(workdir); err == nil {
		workspacePaths = append(workspacePaths, realWorkdir)
	}

	readPaths := append(macOSReadOnlyRoots(), workspacePaths...)
	readPaths = append(readPaths, sandboxReadPaths(workdir, cfg.Sandbox.ReadPaths)...)
	if commandDir := filepath.Dir(resolvedCommand); commandDir != "." && commandDir != string(filepath.Separator) {
		readPaths = append(readPaths, commandDir)
		if realCommandDir, err := filepath.EvalSymlinks(commandDir); err == nil {
			readPaths = append(readPaths, realCommandDir)
		}
	}

	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(deny default)\n")
	b.WriteString("(allow process-fork)\n")
	b.WriteString("(allow process-exec)\n")
	b.WriteString("(allow sysctl-read)\n")
	b.WriteString("(allow mach-lookup)\n")
	b.WriteString("(allow signal (target self))\n")
	b.WriteString("(allow file-read-metadata)\n")
	for _, path := range compactPaths(readPaths) {
		fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", path)
	}
	b.WriteString("(allow file-read* (literal \"/\"))\n")
	for _, path := range compactPaths(workspacePaths) {
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", path)
	}
	b.WriteString("(allow file-read* file-write* (literal \"/dev/null\") (literal \"/dev/random\") (literal \"/dev/urandom\"))\n")
	if network != nil && network.mode == networkModeDomainLimited {
		b.WriteString("(deny network*)\n")
		hostPort := strings.TrimPrefix(network.proxyURL, "http://")
		fmt.Fprintf(&b, "(allow network-outbound (remote tcp %q))\n", hostPort)
	} else if boolDefault(cfg.Sandbox.Network.Enabled, false) {
		b.WriteString("(allow network*)\n")
	} else {
		b.WriteString("(deny network*)\n")
	}
	return b.String(), nil
}

func macOSReadOnlyRoots() []string {
	return append([]string{
		"/usr",
		"/bin",
		"/sbin",
		"/System",
		"/Library",
		"/opt",
		"/private/var/db/dyld",
	}, selectedDeveloperReadPaths()...)
}

// The system git/compiler shims load libraries and SDKs from the selected
// developer installation, which may live outside /Library (for example in an
// Xcode app under /Applications). Discover it before entering the sandbox and
// grant reads only. Like the secure child environment, this lookup deliberately
// excludes the parent's DEVELOPER_DIR override.
var selectedDeveloperReadPaths = sync.OnceValue(func() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/xcode-select", "-p")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	output, err := cmd.Output()
	if err != nil {
		return nil
	}
	return developerReadPaths(strings.TrimSpace(string(output)))
})

func developerReadPaths(dir string) []string {
	if !filepath.IsAbs(dir) {
		return nil
	}
	dir = filepath.Clean(dir)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil
	}
	paths := []string{dir}
	// Xcode also loads sibling shared frameworks from its application bundle.
	contents := filepath.Dir(dir)
	if filepath.Base(contents) == "Contents" && strings.EqualFold(filepath.Ext(filepath.Dir(contents)), ".app") {
		paths = append(paths, contents)
	}
	return sandboxReadPaths("", paths)
}

func boolDefault(value *bool, fallback bool) bool {
	if value == nil {
		return fallback
	}
	return *value
}
