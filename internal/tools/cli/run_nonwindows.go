//go:build !windows

package cli

import (
	"context"
	"os/exec"
)

func runCommandProcess(_ context.Context, cmd *exec.Cmd) error {
	configureCommandProcess(cmd)
	cmd.Cancel = func() error {
		return terminateCommandProcess(cmd)
	}
	return cmd.Run()
}
