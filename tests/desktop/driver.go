// Package desktop drives the compiled Manifold app the way a person does:
// through the window, menus and controls that the operating system exposes to
// assistive technology. See README.md for how to run it.
package desktop

import (
	"errors"
	"strings"
)

// Roles shared by the macOS and Windows adapters. README.md maps them to the
// native names.
const (
	Window   = "window"
	Button   = "button"
	TextBox  = "textbox"
	Select   = "select"
	Checkbox = "checkbox"
	Link     = "link"
	Heading  = "heading"
	Text     = "text"
)

// Element is one control as assistive technology sees it.
type Element struct {
	Role    string `json:"role"`
	Name    string `json:"name,omitempty"`
	Value   string `json:"value,omitempty"`
	Enabled bool   `json:"enabled"`
}

// driver is one operating system's accessibility API. Every method addresses
// the process the test started and no other.
type driver interface {
	// ready reports why this session may not drive other apps.
	ready() error
	elements(pid int) ([]Element, error)
	// press activates the first enabled control with this role and name.
	press(pid int, role, name string) error
	// write focuses a text control, replaces its contents and types text.
	write(pid int, role, name, text string) error
	// quit uses the control a person would: Quit on macOS and Windows.
	quit(pid int) error
	// screenshot captures only windows that belong to pid.
	screenshot(pid int, path string) error
}

var errNotFound = errors.New("no such control")

// shows reports whether an element with this role has the text as its name or
// value. Case is ignored because a webview reports text the way CSS draws it,
// so an uppercase style turns "Provider" into "PROVIDER".
func (e Element) shows(role, text string) bool {
	text = strings.ToLower(text)
	return (role == "" || e.Role == role) &&
		(strings.Contains(strings.ToLower(e.Name), text) || strings.Contains(strings.ToLower(e.Value), text))
}
