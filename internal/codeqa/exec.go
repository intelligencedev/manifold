package codeqa

import (
	"context"
	"fmt"
	"strings"
	"time"

	"manifold/internal/commandexec"
	"manifold/internal/config"
	"manifold/internal/sandbox"
	"manifold/internal/tools/cli"
)

type CommandRequest struct {
	Command string
	Args    []string
	Timeout time.Duration
	Stdin   string
}

type CommandResult struct {
	OK         bool
	ExitCode   int
	Stdout     string
	Stderr     string
	DurationMs int64
	Truncated  bool
}

type CommandRunner interface {
	Run(ctx context.Context, dir string, req CommandRequest) (CommandResult, error)
	LookPath(file string) (string, error)
}

type CLICommandRunner struct {
	exec    cli.Executor
	allowed map[string]struct{}
	// mode is the effective sandbox mode used for capability probes so LookPath
	// agrees with how execution resolves binaries (inherited parent PATH and
	// explicit paths in off mode; the secure synthetic PATH otherwise).
	mode config.SandboxMode
}

func NewCLICommandRunner(executor cli.Executor, allowedCommands []string) *CLICommandRunner {
	allowed := make(map[string]struct{}, len(allowedCommands)+1)
	for _, command := range allowedCommands {
		command = strings.TrimSpace(command)
		if command == "" {
			continue
		}
		allowed[command] = struct{}{}
	}
	allowed["git"] = struct{}{}
	return &CLICommandRunner{exec: executor, allowed: allowed, mode: config.SandboxModeEnforced}
}

// WithSandboxMode sets the effective sandbox mode used by LookPath probes.
// Chained at construction time by the host that resolved the launch mode.
func (r *CLICommandRunner) WithSandboxMode(mode config.SandboxMode) *CLICommandRunner {
	r.mode = mode
	return r
}

func (r *CLICommandRunner) LookPath(file string) (string, error) {
	if !r.isAllowed(file) {
		return "", fmt.Errorf("command %q is not allowed", file)
	}
	return commandexec.LookPathWithMode(context.Background(), file, r.mode)
}

func (r *CLICommandRunner) Run(ctx context.Context, dir string, req CommandRequest) (CommandResult, error) {
	if !r.isAllowed(req.Command) {
		return CommandResult{}, fmt.Errorf("command %q is not allowed", req.Command)
	}
	ctx = sandbox.WithBaseDir(ctx, dir)
	res, err := r.exec.Run(ctx, cli.ExecRequest{
		Command: req.Command,
		Args:    req.Args,
		Timeout: req.Timeout,
		Stdin:   req.Stdin,
	})
	if err != nil {
		return CommandResult{}, err
	}
	return CommandResult{
		OK:         res.OK,
		ExitCode:   res.ExitCode,
		Stdout:     res.Stdout,
		Stderr:     res.Stderr,
		DurationMs: res.Duration,
		Truncated:  res.Truncated,
	}, nil
}

func (r *CLICommandRunner) isAllowed(command string) bool {
	command = strings.TrimSpace(command)
	if command == "" {
		return false
	}
	_, ok := r.allowed[command]
	return ok
}
