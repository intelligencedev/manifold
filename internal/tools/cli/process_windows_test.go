package cli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

const windowsJobTestRole = "MANIFOLD_WINDOWS_JOB_TEST_ROLE"
const windowsJobTestReady = "MANIFOLD_WINDOWS_JOB_TEST_READY"

func TestWindowsCommandJobCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	ready := filepath.Join(t.TempDir(), "processes.json")
	cmd := windowsJobTestCommand(t, ctx, "parent", ready)
	finished := make(chan error, 1)
	go func() { finished <- runCommandProcess(ctx, cmd) }()

	processes := waitForWindowsJobTestProcesses(t, ready)
	cancel()
	select {
	case err := <-finished:
		require.Error(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("command did not return after cancellation")
	}
	requireWindowsJobProcessesExited(t, processes)
}

func TestWindowsCommandJobHostExit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()

	ready := filepath.Join(t.TempDir(), "processes.json")
	host := windowsJobTestCommand(t, ctx, "host", ready)
	require.NoError(t, host.Start())
	t.Cleanup(func() {
		_ = host.Process.Kill()
		if host.ProcessState == nil {
			_ = host.Wait()
		}
	})

	processes := waitForWindowsJobTestProcesses(t, ready)
	require.NoError(t, host.Process.Kill())
	require.Error(t, host.Wait())
	requireWindowsJobProcessesExited(t, processes)
}

func TestWindowsCommandJobHelper(t *testing.T) {
	ready := os.Getenv(windowsJobTestReady)
	switch os.Getenv(windowsJobTestRole) {
	case "host":
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		require.NoError(t, runCommandProcess(ctx, windowsJobTestCommand(t, ctx, "parent", ready)))
	case "parent":
		grandchild := windowsJobTestCommand(t, t.Context(), "grandchild", ready)
		require.NoError(t, grandchild.Start())
		data, err := json.Marshal([]int{os.Getpid(), grandchild.Process.Pid})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(ready+".tmp", data, 0o600))
		require.NoError(t, os.Rename(ready+".tmp", ready))
		_ = grandchild.Wait()
	case "grandchild":
		// A deadline bounds the test helper's lifetime even if cleanup fails.
		time.Sleep(35 * time.Second)
	}
}

func windowsJobTestCommand(t *testing.T, ctx context.Context, role, ready string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestWindowsCommandJobHelper$")
	cmd.Env = append(os.Environ(), windowsJobTestRole+"="+role, windowsJobTestReady+"="+ready)
	cmd.WaitDelay = time.Second
	return cmd
}

func waitForWindowsJobTestProcesses(t *testing.T, ready string) []windows.Handle {
	t.Helper()
	var pids []int
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(ready)
		return err == nil && json.Unmarshal(data, &pids) == nil
	}, 10*time.Second, 25*time.Millisecond, "the command must start and spawn a descendant")
	require.Len(t, pids, 2)
	var handles []windows.Handle
	for _, pid := range pids {
		handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = windows.TerminateProcess(handle, 1)
			_ = windows.CloseHandle(handle)
		})
		handles = append(handles, handle)
	}
	return handles
}

func requireWindowsJobProcessesExited(t *testing.T, handles []windows.Handle) {
	t.Helper()
	for _, handle := range handles {
		status, err := windows.WaitForSingleObject(handle, 5000)
		require.NoError(t, err)
		require.Equal(t, uint32(windows.WAIT_OBJECT_0), status, "process survived job shutdown")
	}
}
