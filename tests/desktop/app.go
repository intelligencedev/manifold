package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"manifold/internal/desktoptest"
	"manifold/internal/profile"
)

const (
	pollInterval = 100 * time.Millisecond
	// readyTimeout covers a cold start, including store creation.
	readyTimeout = 60 * time.Second
	// quitTimeout is longer than the app's own drain deadline.
	quitTimeout = 20 * time.Second
	logTail     = 200
)

// report is the evidence one native run leaves behind. It describes only the
// fixture: synthetic data, the app's own window and its own processes.
type report struct {
	OS        string   `json:"os"`
	Arch      string   `json:"arch"`
	Revision  string   `json:"revision"`
	Tags      string   `json:"tags"`
	Scenario  string   `json:"scenario"`
	PID       int      `json:"pid"`
	Processes []string `json:"processes"`
	Phases    []phase  `json:"phases"`
	Result    string   `json:"result"`
}

type phase struct {
	Name         string `json:"name"`
	Milliseconds int64  `json:"milliseconds"`
	Error        string `json:"error,omitempty"`
}

// app is one launch of the test app and everything it owns.
type app struct {
	driver   driver
	root     string        // the fixture
	evidence string        // where the report goes
	interval time.Duration // between polls

	cmd       *exec.Cmd
	exited    chan struct{} // closed once Wait returns
	exitErr   error         // valid after exited is closed
	processes []process
	report    report
}

// process is something the app started, directly or not.
type process struct {
	PID  int
	Name string
}

// launch starts the executable on a scenario. The caller must call cleanUp.
func launch(d driver, executable, scenario, endpoint, root, evidence string) (*app, error) {
	logFile, err := os.Create(filepath.Join(root, "app.log"))
	if err != nil {
		return nil, err
	}
	defer logFile.Close()
	cmd := exec.Command(executable)
	cmd.Dir = root
	cmd.Env = desktoptest.Environ(scenario, root, endpoint)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	ownProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	a := &app{
		driver: d, root: root, evidence: evidence, interval: pollInterval,
		cmd: cmd, exited: make(chan struct{}),
		report: report{
			OS: runtime.GOOS, Arch: runtime.GOARCH, Revision: revision(), Tags: releaseTags + "," + testTag,
			Scenario: scenario, PID: cmd.Process.Pid, Result: "incomplete",
		},
	}
	go func() {
		a.exitErr = cmd.Wait()
		close(a.exited)
	}()
	return a, nil
}

// do runs and times one named phase. A failed phase leaves a screenshot, the
// accessibility tree and the app's log.
func (a *app) do(name string, run func() error) error {
	start := time.Now()
	err := run()
	result := phase{Name: name, Milliseconds: time.Since(start).Milliseconds()}
	if err != nil {
		err = fmt.Errorf("%s: %w", name, err)
		result.Error = a.redact(err.Error())
	}
	a.report.Phases = append(a.report.Phases, result)
	if err != nil {
		a.report.Result = "failed"
		return errors.Join(err, a.capture(name))
	}
	return nil
}

// poll repeats attempt until it is done, the app exits or the time is up.
func (a *app) poll(timeout time.Duration, attempt func() (done bool, err error)) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		done, err := attempt()
		if done {
			return err
		}
		select {
		case <-a.exited:
			return fmt.Errorf("the app exited early: %v", a.exitErr)
		case <-deadline.C:
			return errors.Join(fmt.Errorf("not done within %s", timeout), err)
		case <-time.After(a.interval):
		}
	}
}

// waitFor blocks until a control with this role shows the text. An empty role
// matches any control.
func (a *app) waitFor(role, text string, timeout time.Duration) error {
	return a.do("see "+role+" "+text, func() error {
		return a.poll(timeout, func() (bool, error) {
			elements, err := a.driver.elements(a.report.PID)
			if err != nil {
				return false, err
			}
			return slices.ContainsFunc(elements, func(e Element) bool { return e.shows(role, text) }), nil
		})
	})
}

func (a *app) press(role, name string, timeout time.Duration) error {
	return a.act("press "+name, timeout, func() error { return a.driver.press(a.report.PID, role, name) })
}

// write replaces a text control's contents. Keys reach the app asynchronously,
// so it returns only once the control shows all of the text. It cannot be used
// on a password field, which never reports its value.
func (a *app) write(name, text string, timeout time.Duration) error {
	typed := false
	return a.do("write "+name, func() error {
		return a.poll(timeout, func() (bool, error) {
			if !typed {
				if err := a.driver.write(a.report.PID, TextBox, name, text); err != nil {
					return !errors.Is(err, errNotFound), err
				}
				typed = true
			}
			elements, err := a.driver.elements(a.report.PID)
			if err != nil {
				return false, err
			}
			if slices.ContainsFunc(elements, func(e Element) bool {
				return e.Role == TextBox && strings.EqualFold(e.Name, name) && e.Value == text
			}) {
				return true, nil
			}
			return false, fmt.Errorf("textbox %q does not show the text", name)
		})
	})
}

// act retries an action until its control appears. Any other failure is final.
func (a *app) act(name string, timeout time.Duration, action func() error) error {
	return a.do(name, func() error {
		return a.poll(timeout, func() (bool, error) {
			err := action()
			return !errors.Is(err, errNotFound), err
		})
	})
}

// quit leaves the app as a person would and checks that it took everything
// with it.
func (a *app) quit() error {
	return a.leave("choose quit", func() error { return a.driver.quit(a.report.PID) })
}

// leave ends the app with action and checks that it took everything with it.
func (a *app) leave(name string, action func() error) error {
	a.processes = descendants(a.report.PID)
	for _, p := range a.processes {
		a.report.Processes = append(a.report.Processes, a.redact(p.Name))
	}
	if err := a.act(name, readyTimeout, action); err != nil {
		return err
	}
	if err := a.do("exit", func() error {
		select {
		case <-a.exited:
			return a.exitErr
		case <-time.After(quitTimeout):
			return fmt.Errorf("still running after %s", quitTimeout)
		}
	}); err != nil {
		return err
	}
	if err := a.do("leave nothing behind", a.leftovers); err != nil {
		return err
	}
	a.report.Result = "passed"
	return nil
}

// leftovers reports what outlived the app: a child, the profile's lock, or the
// record of its listener.
func (a *app) leftovers() error {
	var problems []error
	for _, p := range a.processes {
		if p.alive() {
			problems = append(problems, fmt.Errorf("process %d (%s) is still running", p.PID, p.Name))
		}
	}
	dir := filepath.Join(desktoptest.Home(a.root), ".manifold")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if lock, err := profile.Claim(ctx, filepath.Join(dir, "run")); err != nil {
		problems = append(problems, fmt.Errorf("profile is still owned: %w", err))
	} else if err := lock.Release(); err != nil {
		problems = append(problems, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "desktop-api.json")); !errors.Is(err, fs.ErrNotExist) {
		problems = append(problems, errors.New("the listener is still advertised"))
	}
	return errors.Join(problems...)
}

// cleanUp ends whatever the app still owns and writes the report.
func (a *app) cleanUp() error {
	var problems []error
	select {
	case <-a.exited:
	default:
		a.processes = append(a.processes, descendants(a.report.PID)...)
		problems = append(problems, killTree(a.cmd.Process.Pid))
		<-a.exited
	}
	for _, p := range a.processes {
		if p.alive() {
			problems = append(problems, p.kill())
		}
	}
	data, err := json.MarshalIndent(a.report, "", "  ")
	if err != nil {
		return errors.Join(append(problems, err)...)
	}
	return errors.Join(append(problems, os.WriteFile(filepath.Join(a.evidence, "report.json"), data, 0o600))...)
}

var unsafeFileName = regexp.MustCompile(`[^a-z0-9]+`)

// capture records what the app was showing when a phase failed.
func (a *app) capture(phase string) error {
	base := filepath.Join(a.evidence, strings.Trim(unsafeFileName.ReplaceAllString(strings.ToLower(phase), "-"), "-"))
	elements, err := a.driver.elements(a.report.PID)
	var problems []error
	if err != nil {
		problems = append(problems, fmt.Errorf("read controls: %w", err))
	}
	tree, err := json.MarshalIndent(elements, "", "  ")
	problems = append(problems, err, os.WriteFile(base+".controls.json", []byte(a.redact(string(tree))), 0o600))
	if err := a.driver.screenshot(a.report.PID, base+".png"); err != nil {
		problems = append(problems, fmt.Errorf("screenshot: %w", err))
	}
	data, err := os.ReadFile(filepath.Join(a.root, "app.log"))
	lines := strings.Split(a.redact(string(data)), "\n")
	lines = lines[max(0, len(lines)-logTail):]
	problems = append(problems, err, os.WriteFile(base+".log", []byte(strings.Join(lines, "\n")), 0o600))
	return errors.Join(problems...)
}

// secretLike matches tokens the app generates, such as its loopback key.
var secretLike = regexp.MustCompile(`[A-Za-z0-9_-]{32,}`)

func (a *app) redact(text string) string {
	for _, root := range []string{a.root, strings.ReplaceAll(a.root, `\`, `\\`)} {
		text = strings.ReplaceAll(text, root, "<fixture>")
	}
	return secretLike.ReplaceAllString(text, "<redacted>")
}

// revision names the source the running test was started from.
func revision() string {
	head, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	status, err := exec.Command("git", "status", "--porcelain").Output()
	if err != nil || len(status) > 0 {
		return strings.TrimSpace(string(head)) + "+modified"
	}
	return strings.TrimSpace(string(head))
}
