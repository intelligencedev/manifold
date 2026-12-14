package desktop

/*
#cgo LDFLAGS: -framework ApplicationServices
#include <stdlib.h>
#include "ax_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

// hiddenWindow is how long an app may go without a visible window before the
// driver brings it forward.
const hiddenWindow = 3 * time.Second

// accessibility drives one app at a time.
type accessibility struct {
	pid    int
	since  time.Time // when pid was first seen without a window
	raised bool
}

func newDriver() driver { return &accessibility{} }

// raise brings an app forward when its window stays hidden. macOS does not let
// a new app interrupt a full-screen one, and accessibility does not list the
// windows of another Space. It acts once per app, so it never competes with a
// person who goes back to their own work.
func (a *accessibility) raise(pid int) {
	if a.pid != pid {
		a.pid, a.since, a.raised = pid, time.Now(), false
	}
	if !a.raised && time.Since(a.since) >= hiddenWindow {
		a.raised = true
		C.ax_raise(C.pid_t(pid))
	}
}

func (*accessibility) ready() error {
	if !bool(C.ax_trusted()) {
		return errors.New("this process may not control other apps: allow the app that runs the tests " +
			"(Terminal or the CI agent) in System Settings > Privacy & Security > Accessibility")
	}
	return nil
}

func (a *accessibility) elements(pid int) ([]Element, error) {
	raw := C.ax_dump(C.pid_t(pid))
	if raw == nil {
		a.raise(pid)
		return nil, errNotFound
	}
	defer C.free(unsafe.Pointer(raw))
	return parseElements(C.GoString(raw))
}

// parseElements decodes the records documented at ax_dump.
func parseElements(dump string) ([]Element, error) {
	var elements []Element
	for record := range strings.SplitSeq(strings.TrimSuffix(dump, "\x1e"), "\x1e") {
		fields := strings.Split(record, "\x1f")
		if len(fields) != 5 {
			return nil, fmt.Errorf("accessibility record has %d fields", len(fields))
		}
		elements = append(elements, Element{Role: fields[0], Name: fields[1], Value: fields[2], Enabled: fields[3] == "1"})
	}
	return elements, nil
}

func (*accessibility) press(pid int, role, name string) error {
	cRole, cName := C.CString(role), C.CString(name)
	defer C.free(unsafe.Pointer(cRole))
	defer C.free(unsafe.Pointer(cName))
	return axError(C.ax_press(C.pid_t(pid), cRole, cName), "press", role, name)
}

func (*accessibility) write(pid int, role, name, text string) error {
	cRole, cName, cText := C.CString(role), C.CString(name), C.CString(text)
	defer C.free(unsafe.Pointer(cRole))
	defer C.free(unsafe.Pointer(cName))
	defer C.free(unsafe.Pointer(cText))
	return axError(C.ax_write(C.pid_t(pid), cRole, cName, cText), "write", role, name)
}

// quit chooses Quit from the application menu, which follows the Apple menu.
func (*accessibility) quit(pid int) error {
	prefix := C.CString("Quit")
	defer C.free(unsafe.Pointer(prefix))
	return axError(C.ax_menu(C.pid_t(pid), 1, prefix), "choose", "menu item", "Quit")
}

func (*accessibility) screenshot(pid int, path string) error {
	window := C.ax_window(C.pid_t(pid))
	if window == 0 {
		return errors.New("the app has no window on screen")
	}
	output, err := exec.Command("/usr/sbin/screencapture", "-x", "-o", "-l", strconv.Itoa(int(window)), path).CombinedOutput()
	if err != nil {
		return fmt.Errorf("screencapture: %w: %s", err, output)
	}
	return nil
}

func axError(code C.int, verb, role, name string) error {
	switch code {
	case C.AX_OK:
		return nil
	case C.AX_NOT_FOUND:
		return fmt.Errorf("%s %s %q: %w", verb, role, name, errNotFound)
	default:
		return fmt.Errorf("%s %s %q: the app refused", verb, role, name)
	}
}
