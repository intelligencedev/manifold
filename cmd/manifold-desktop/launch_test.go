package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/profile"
)

const (
	launchHelperEnv = "MANIFOLD_LAUNCH_TEST_MODE"
	launchDeadline  = 20 * time.Second
)

// TestMain lets the tests launch real processes that share a profile. The
// helper runs the production launcher with a recording app in place of the
// backend and window. It reaches neither Wails nor the user's profile.
func TestMain(m *testing.M) {
	if mode := os.Getenv(launchHelperEnv); mode != "" {
		if err := launchHelper(mode); err != nil {
			// The parent checks this fixture error as part of the helper
			// protocol. Diagnostic logs intentionally omit arbitrary errors.
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

// launchHelper reports its progress on stdout and takes one command per line
// on stdin. Mode "fail" makes startup fail after the backend has started.
func launchHelper(mode string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	commands := bufio.NewScanner(os.Stdin)
	journal := func(event string) error {
		file, err := os.OpenFile(filepath.Join(home, "journal"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, writeErr := fmt.Fprintf(file, "%d %s\n", os.Getpid(), event)
		return errors.Join(writeErr, file.Close())
	}
	timeout := time.Duration(0)
	if mode == "impatient" {
		timeout = 200 * time.Millisecond
	}
	return launcher{
		lockDir: filepath.Join(home, ".manifold", "run"),
		timeout: timeout,
		serve: func(lock *profile.Lock) error {
			for _, event := range []string{"profile-write", "backend", "scheduler"} {
				if err := journal(event); err != nil {
					return err
				}
			}
			if mode == "fail" {
				return errors.New("injected startup failure")
			}
			// Stands in for state only the serving owner may write.
			if err := os.WriteFile(ownerRecordPath(home), fmt.Appendf(nil, "%d\n", os.Getpid()), 0o600); err != nil {
				return err
			}
			fmt.Println("starting")
			for commands.Scan() {
				switch commands.Text() {
				case "ready":
					if err := lock.MarkReady(); err != nil {
						return err
					}
				case "closing":
					if err := lock.MarkClosing(); err != nil {
						return err
					}
				case "exit":
					return os.Remove(ownerRecordPath(home))
				}
				fmt.Println("ok")
			}
			return commands.Err()
		},
		handOff: func(args []string) error {
			fmt.Println("handoff", strings.Join(args, " "))
			return nil
		},
	}.launch(context.Background(), os.Args[1:])
}

type launchProcess struct {
	t      *testing.T
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  chan string
	stderr *strings.Builder
	waited bool
}

func startLaunch(t *testing.T, home, mode string, args ...string) *launchProcess {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(executable, args...)
	cmd.Env = append(os.Environ(), launchHelperEnv+"="+mode, "HOME="+home, "USERPROFILE="+home)
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	p := &launchProcess{t: t, cmd: cmd, stdin: stdin, lines: make(chan string, 16), stderr: &strings.Builder{}}
	cmd.Stderr = p.stderr
	require.NoError(t, cmd.Start())
	go func() {
		defer close(p.lines)
		for scanner := bufio.NewScanner(stdout); scanner.Scan(); {
			p.lines <- scanner.Text()
		}
	}()
	t.Cleanup(func() {
		if !p.waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return p
}

func (p *launchProcess) expect(want string) {
	p.t.Helper()
	select {
	case line, ok := <-p.lines:
		require.True(p.t, ok, "process ended before %q: %s", want, p.stderr)
		require.Equal(p.t, want, line)
	case <-time.After(launchDeadline):
		p.t.Fatalf("no %q within %s", want, launchDeadline)
	}
}

func (p *launchProcess) send(command string) {
	p.t.Helper()
	_, err := fmt.Fprintln(p.stdin, command)
	require.NoError(p.t, err)
}

// do sends a command the owner acknowledges.
func (p *launchProcess) do(command string) {
	p.t.Helper()
	p.send(command)
	p.expect("ok")
}

// wait drains the output first: Wait closes the pipe the reader still uses.
func (p *launchProcess) wait() error {
	p.t.Helper()
	for range p.lines {
	}
	p.waited = true
	return p.cmd.Wait()
}

func journalOwners(t *testing.T, home string) map[string]int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "journal"))
	require.NoError(t, err)
	owners := map[string]int{}
	for line := range strings.Lines(string(data)) {
		pid, _, _ := strings.Cut(line, " ")
		owners[pid]++
	}
	return owners
}

func ownerRecordPath(home string) string { return filepath.Join(home, ".manifold", "owner-record") }

func ownerRecord(t *testing.T, home string) string {
	t.Helper()
	data, err := os.ReadFile(ownerRecordPath(home))
	require.NoError(t, err)
	return string(data)
}

func TestLaunchDuringOwnerStartupIsRejected(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	owner := startLaunch(t, home, "normal")
	owner.expect("starting")
	record := ownerRecord(t, home)

	second := startLaunch(t, home, "impatient")
	require.Error(t, second.wait())
	assert.Contains(t, second.stderr.String(), profile.ErrBusy.Error())

	assert.Len(t, journalOwners(t, home), 1)
	assert.Equal(t, record, ownerRecord(t, home))
	owner.do("ready")
}

func TestLaunchWhileServingForwardsOnlyDeepLink(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "plain", want: "handoff "},
		{name: "deep link", args: []string{"--other", "manifold://chat"}, want: "handoff manifold://chat"},
		{name: "invalid link", args: []string{"manifold://chat?prompt=delete", "run"}, want: "handoff "},
	}
	home := t.TempDir()
	owner := startLaunch(t, home, "normal")
	owner.expect("starting")
	owner.do("ready")
	record := ownerRecord(t, home)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			second := startLaunch(t, home, "normal", tt.args...)
			second.expect(tt.want)
			require.NoError(t, second.wait())
			assert.Len(t, journalOwners(t, home), 1)
			assert.Equal(t, record, ownerRecord(t, home))
		})
	}
	owner.send("exit")
	require.NoError(t, owner.wait())
	assert.NoFileExists(t, ownerRecordPath(home))
}

func TestConcurrentLaunchesStartOneBackend(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	const launches = 6
	processes := make([]*launchProcess, launches)
	for i := range processes {
		processes[i] = startLaunch(t, home, "impatient")
	}
	owners := 0
	for _, p := range processes {
		select {
		case line, ok := <-p.lines:
			if ok {
				require.Equal(t, "starting", line)
				owners++
				continue
			}
			require.Error(t, p.wait())
		case <-time.After(launchDeadline):
			t.Fatal("launch neither started nor gave up")
		}
	}
	assert.Equal(t, 1, owners)
	assert.Len(t, journalOwners(t, home), 1)
}

func TestRelaunchAfterOwnerEnds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		end  func(t *testing.T, owner *launchProcess)
	}{
		{name: "crash", end: func(t *testing.T, owner *launchProcess) {
			require.NoError(t, owner.cmd.Process.Kill())
			require.Error(t, owner.wait())
		}},
		{name: "quit", end: func(t *testing.T, owner *launchProcess) {
			owner.send("exit")
			require.NoError(t, owner.wait())
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			owner := startLaunch(t, home, "normal")
			owner.expect("starting")
			owner.do("ready")
			tt.end(t, owner)
			next := startLaunch(t, home, "normal")
			next.expect("starting")
			assert.Len(t, journalOwners(t, home), 2)
		})
	}
}

func TestRelaunchWhileOwnerDrainsTakesOver(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	owner := startLaunch(t, home, "normal")
	owner.expect("starting")
	owner.do("ready")
	owner.do("closing")

	next := startLaunch(t, home, "normal")
	select {
	case line := <-next.lines:
		t.Fatalf("launch did not wait for the draining owner: %q", line)
	case <-time.After(200 * time.Millisecond):
	}
	assert.Len(t, journalOwners(t, home), 1)
	owner.send("exit")
	require.NoError(t, owner.wait())
	next.expect("starting")
}

func TestFailedStartupReleasesProfile(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	failed := startLaunch(t, home, "fail")
	require.Error(t, failed.wait())
	assert.Contains(t, failed.stderr.String(), "injected startup failure")
	next := startLaunch(t, home, "normal")
	next.expect("starting")
}

func TestStartupFailureEvent(t *testing.T) {
	require.Equal(t, "app.profile.busy", startupFailureEvent(fmt.Errorf("profile: %w", profile.ErrBusy)))
	require.Equal(t, "app.start.failed", startupFailureEvent(errors.New("private startup details")))
}

func TestRetiredLaunchOptionsFailClosed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args []string
		err  bool
	}{
		{"no arguments", nil, false},
		{"link", []string{"manifold://chat"}, false},
		{"unrelated option", []string{"-NSDocumentRevisionsDebugMode", "YES"}, false},
		{"word that is not an option", []string{"sandbox"}, false},
		{"sandbox", []string{"--sandbox=off"}, true},
		{"single dash sandbox", []string{"-sandbox", "off"}, true},
		{"chrome opt out", []string{"--connected-chrome=false"}, true},
		{"chrome after a link", []string{"manifold://chat", "-connected-chrome"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := rejectRetiredOptions(tc.args)
			if tc.err {
				require.ErrorIs(t, err, errRetiredOption)
				return
			}
			require.NoError(t, err)
		})
	}
}
