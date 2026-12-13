package desktop

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

//go:embed uia_windows.ps1
var uiaScript []byte

const (
	// uiaNotFound is the script's exit code for a missing control or window.
	uiaNotFound = 3
	uiaTimeout  = 30 * time.Second
)

type uiAutomation struct{}

func newDriver() driver { return uiAutomation{} }

func (uiAutomation) ready() error {
	// A service or SSH session has no desktop for UI Automation to read.
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return fmt.Errorf("find the Windows session: %w", err)
	}
	if session == 0 {
		return errors.New("session 0 has no desktop: run the tests from a signed-in user's session")
	}
	return nil
}

type uiaRequest struct {
	Action string `json:"action"`
	PID    int    `json:"pid"`
	Role   string `json:"role"`
	Name   string `json:"name"`
	Text   string `json:"text"`
}

func (r uiaRequest) run() ([]byte, error) {
	dir, err := os.MkdirTemp("", "manifold-uia-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	script := filepath.Join(dir, "uia.ps1")
	if err := os.WriteFile(script, uiaScript, 0o600); err != nil {
		return nil, err
	}
	input, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), uiaTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Sta", "-ExecutionPolicy", "Bypass", "-File", script)
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if exit.ExitCode() == uiaNotFound {
			err = errNotFound
		} else {
			err = fmt.Errorf("%w: %s", err, exit.Stderr)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s %s %q: %w", r.Action, r.Role, r.Name, err)
	}
	return output, nil
}

func (uiAutomation) elements(pid int) ([]Element, error) {
	output, err := uiaRequest{Action: "elements", PID: pid}.run()
	if err != nil {
		return nil, err
	}
	var elements []Element
	if err := json.Unmarshal(output, &elements); err != nil {
		return nil, fmt.Errorf("decode elements: %w", err)
	}
	return elements, nil
}

func (uiAutomation) press(pid int, role, name string) error {
	_, err := uiaRequest{Action: "press", PID: pid, Role: role, Name: name}.run()
	return err
}

func (uiAutomation) write(pid int, role, name, text string) error {
	_, err := uiaRequest{Action: "write", PID: pid, Role: role, Name: name, Text: text}.run()
	return err
}

func (uiAutomation) quit(pid int) error {
	_, err := uiaRequest{Action: "quit", PID: pid}.run()
	return err
}

func (uiAutomation) screenshot(pid int, path string) error {
	_, err := uiaRequest{Action: "screenshot", PID: pid, Text: path}.run()
	return err
}
