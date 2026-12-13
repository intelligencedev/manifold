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
	"unsafe"
)

type accessibility struct{}

func newDriver() driver { return accessibility{} }

func (accessibility) ready() error {
	if !bool(C.ax_trusted()) {
		return errors.New("this process may not control other apps: allow the app that runs the tests " +
			"(Terminal or the CI agent) in System Settings > Privacy & Security > Accessibility")
	}
	return nil
}

func (accessibility) elements(pid int) ([]Element, error) {
	raw := C.ax_dump(C.pid_t(pid))
	if raw == nil {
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

func (accessibility) press(pid int, role, name string) error {
	cRole, cName := C.CString(role), C.CString(name)
	defer C.free(unsafe.Pointer(cRole))
	defer C.free(unsafe.Pointer(cName))
	return axError(C.ax_press(C.pid_t(pid), cRole, cName), "press", role, name)
}

func (accessibility) write(pid int, role, name, text string) error {
	cRole, cName, cText := C.CString(role), C.CString(name), C.CString(text)
	defer C.free(unsafe.Pointer(cRole))
	defer C.free(unsafe.Pointer(cName))
	defer C.free(unsafe.Pointer(cText))
	return axError(C.ax_write(C.pid_t(pid), cRole, cName, cText), "write", role, name)
}

// quit chooses Quit from the application menu, which follows the Apple menu.
func (accessibility) quit(pid int) error {
	prefix := C.CString("Quit")
	defer C.free(unsafe.Pointer(prefix))
	return axError(C.ax_menu(C.pid_t(pid), 1, prefix), "choose", "menu item", "Quit")
}

func (accessibility) screenshot(pid int, path string) error {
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
