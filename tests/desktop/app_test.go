package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/desktoptest"
	"manifold/internal/profile"
)

// TestMain doubles as the app under test: the harness launches this binary
// with a fixture environment, so its own behavior is tested on every platform.
func TestMain(m *testing.M) {
	// A selected test in a fixture subprocess runs the real private
	// backend. The harness fake app is launched without test arguments.
	if scenario := os.Getenv(desktoptest.ScenarioEnv); scenario == "" || scenario == desktoptest.Delegation {
		if len(os.Args) == 2 && os.Args[1] == "child" {
			time.Sleep(time.Hour)
		}
		if len(os.Args) == 3 && os.Args[1] == "release" {
			if err := fakeRelease(os.Args[2]); err != nil {
				log.Fatal(err)
			}
			return
		}
		os.Exit(m.Run())
	}
	if err := fakeApp(); err != nil {
		log.Fatal(err)
	}
}

// fakeApp owns the profile, starts a child and runs until the fixture holds a
// file called quit. A file called leak makes it abandon the child.
func fakeApp() error {
	root := os.Getenv(desktoptest.RootEnv)
	if err := desktoptest.Prepare(); err != nil {
		return err
	}
	dir := filepath.Join(desktoptest.Home(root), ".manifold")
	lock, err := profile.Claim(context.Background(), filepath.Join(dir, "run"))
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	child := exec.Command(executable, "child")
	if err := child.Start(); err != nil {
		return err
	}
	fmt.Println("listening with token", strings.Repeat("s3cret", 8), "in", root)
	if err := os.WriteFile(filepath.Join(root, "up"), nil, 0o600); err != nil {
		return err
	}
	for !exists(filepath.Join(root, "quit")) {
		time.Sleep(10 * time.Millisecond)
	}
	if exists(filepath.Join(root, "leak")) {
		return lock.Release()
	}
	if err := child.Process.Kill(); err != nil {
		return err
	}
	_ = child.Wait()
	return lock.Release()
}

// fakeRelease stands in for a release app that reaches one stage of startup
// in the home directory it is given.
func fakeRelease(mode string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if mode == "isolated" {
		// Compare files, not names: the default macOS temporary directory is
		// reached through a symbolic link.
		cwd, err := os.Stat(".")
		if err != nil {
			return err
		}
		work, err := os.Stat(filepath.Join(home, "work"))
		if err != nil {
			return err
		}
		if !os.SameFile(cwd, work) || os.Getenv("CFFIXED_USER_HOME") != home || os.Getenv("MANIFOLD_DESKTOP_APP") != "" || os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("WEBVIEW2_USER_DATA_FOLDER") != filepath.Join(home, "webview") {
			return errors.New("release subprocess inherited host settings")
		}
		mode = "ready"
	}
	dir := filepath.Join(home, ".manifold")
	var lock *profile.Lock
	if mode != "unowned" {
		if lock, err = profile.Claim(context.Background(), filepath.Join(dir, "run")); err != nil {
			return err
		}
	}
	if mode == "exits" {
		return errors.New("cannot start")
	}
	if mode != "no-skills" {
		skill := filepath.Join(dir, "skills", "warpp-workflow-authoring", "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(skill), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(skill, nil, 0o600); err != nil {
			return err
		}
	}
	if mode == "ready" || mode == "no-skills" {
		if err := lock.MarkReady(); err != nil {
			return err
		}
	}
	time.Sleep(time.Hour)
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// fakeDriver shows "Ready" once the fake app is up and quits it by file.
type fakeDriver struct {
	root   string
	stuck  bool // ignores quit
	writes atomic.Int32
	typed  string // what the textbox shows in the end
	shown  int    // how much of it has arrived
}

func (*fakeDriver) ready() error { return nil }

func (d *fakeDriver) elements(int) ([]Element, error) {
	if !exists(filepath.Join(d.root, "up")) {
		return nil, errNotFound
	}
	d.shown = min(d.shown+1, len(d.typed))
	return []Element{
		{Role: Heading, Name: "Ready", Enabled: true},
		{Role: Text, Value: "from " + d.root},
		{Role: TextBox, Name: "MESSAGE", Value: d.typed[:d.shown], Enabled: true},
	}, nil
}

func (d *fakeDriver) press(_ int, role, name string) error {
	if role != Button || name != "Go" {
		return errNotFound
	}
	return errors.New("the app refused")
}

func (d *fakeDriver) write(_ int, _, _, text string) error {
	if d.writes.Add(1) < 3 {
		return errNotFound
	}
	d.typed, d.shown = strings.TrimSuffix(text, "lost"), 0
	return nil
}

func (d *fakeDriver) quit(int) error {
	if d.stuck {
		return nil
	}
	return os.WriteFile(filepath.Join(d.root, "quit"), nil, 0o600)
}

func (*fakeDriver) screenshot(_ int, path string) error {
	return os.WriteFile(path, []byte("png"), 0o600)
}

func startFake(t *testing.T) (*app, *fakeDriver) {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)
	root := fixtureRoot(t)
	d := &fakeDriver{root: root}
	a, err := launch(d, executable, desktoptest.FirstRun, "", root, t.TempDir())
	require.NoError(t, err)
	a.interval = 10 * time.Millisecond
	t.Cleanup(func() { assert.NoError(t, a.cleanUp()) })
	return a, d
}

// fixtureRoot returns a new root that Prepare accepts. testing's own temporary
// directories are nested too deep.
func fixtureRoot(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("", desktoptest.RootPrefix)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.RemoveAll(root)) })
	return root
}

func savedReport(t *testing.T, a *app) report {
	t.Helper()
	require.NoError(t, a.cleanUp())
	data, err := os.ReadFile(filepath.Join(a.evidence, "report.json"))
	require.NoError(t, err)
	var saved report
	require.NoError(t, json.Unmarshal(data, &saved))
	return saved
}

func TestAppPassesOnlyAfterACleanQuit(t *testing.T) {
	a, d := startFake(t)
	require.NoError(t, a.waitFor(Heading, "Ready", 20*time.Second))
	require.NoError(t, a.write("Message", "hello", 5*time.Second))
	assert.EqualValues(t, 3, d.writes.Load(), "a missing control must be retried")
	assert.Equal(t, len("hello"), d.shown, "write must wait for every key")
	require.NoError(t, a.quit())

	saved := savedReport(t, a)
	assert.Equal(t, "passed", saved.Result)
	assert.Equal(t, desktoptest.FirstRun, saved.Scenario)
	assert.NotEmpty(t, saved.Revision)
	assert.Len(t, saved.Processes, 1)
	names := make([]string, 0, len(saved.Phases))
	for _, p := range saved.Phases {
		names = append(names, p.Name)
	}
	assert.Equal(t, []string{"see heading Ready", "write Message", "choose quit", "exit", "leave nothing behind"}, names)
}

func TestWriteReportsLostKeys(t *testing.T) {
	a, d := startFake(t)
	require.NoError(t, a.waitFor(Heading, "Ready", 20*time.Second))
	require.ErrorContains(t, a.write("Message", "hello lost", time.Second), `textbox "Message" does not show the text`)
	assert.EqualValues(t, 3, d.writes.Load(), "typing again could hide the loss")
}

func TestAppTimeoutLeavesUsefulEvidence(t *testing.T) {
	a, _ := startFake(t)
	require.NoError(t, a.waitFor(Heading, "Ready", 20*time.Second))

	err := a.waitFor(Button, "Never", 50*time.Millisecond)

	require.ErrorContains(t, err, "see button Never: not done within 50ms")
	controls, err := os.ReadFile(filepath.Join(a.evidence, "see-button-never.controls.json"))
	require.NoError(t, err)
	assert.Contains(t, string(controls), "Ready")
	assert.NotContains(t, string(controls), a.root)
	assert.FileExists(t, filepath.Join(a.evidence, "see-button-never.png"))
	logged, err := os.ReadFile(filepath.Join(a.evidence, "see-button-never.log"))
	require.NoError(t, err)
	assert.Contains(t, string(logged), "listening with token <redacted> in <fixture>")
	saved := savedReport(t, a)
	assert.Equal(t, "failed", saved.Result)
	require.Len(t, saved.Phases, 2)
	assert.Contains(t, saved.Phases[1].Error, "not done within 50ms")
}

func TestAppRefusedControlIsNotRetried(t *testing.T) {
	a, _ := startFake(t)
	require.NoError(t, a.waitFor(Heading, "Ready", 20*time.Second))
	start := time.Now()
	require.ErrorContains(t, a.press(Button, "Go", time.Minute), "the app refused")
	assert.Less(t, time.Since(start), 30*time.Second)
}

func TestAppReportsALeakedChild(t *testing.T) {
	a, d := startFake(t)
	require.NoError(t, a.waitFor(Heading, "Ready", 20*time.Second))
	require.NoError(t, os.WriteFile(filepath.Join(d.root, "leak"), nil, 0o600))

	require.ErrorContains(t, a.quit(), "is still running")

	assert.Equal(t, "failed", savedReport(t, a).Result)
	assert.Empty(t, stillAlive(a), "cleaning up must end the leaked child")
}

func TestAppCleanUpEndsAStuckApp(t *testing.T) {
	a, d := startFake(t)
	require.NoError(t, a.waitFor(Heading, "Ready", 20*time.Second))
	d.stuck = true
	require.Len(t, descendants(a.report.PID), 1)

	saved := savedReport(t, a)

	assert.Equal(t, "incomplete", saved.Result, "a run that never quit must not pass")
	assert.Empty(t, stillAlive(a))
	assert.Empty(t, descendants(a.report.PID))
}

func TestAppExitingEarlyIsReported(t *testing.T) {
	root := fixtureRoot(t)
	executable, err := os.Executable()
	require.NoError(t, err)
	a, err := launch(&fakeDriver{root: root}, executable, "unknown", "", root, t.TempDir())
	require.NoError(t, err)
	a.interval = 10 * time.Millisecond
	require.ErrorContains(t, a.waitFor(Heading, "Ready", 20*time.Second), "the app exited early")
	require.NoError(t, a.cleanUp())
}

// stillAlive polls briefly because a killed process lingers until reaped.
func stillAlive(a *app) []process {
	for range 100 {
		var alive []process
		for _, p := range a.processes {
			if p.alive() {
				alive = append(alive, p)
			}
		}
		if len(alive) == 0 {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return a.processes
}
