package computeruse

import (
	"errors"
	"fmt"
	"strings"
)

// The macOS permissions that computer use needs. The embedded driver uses the
// ones given to Manifold.
const (
	AccessAccessibility = "accessibility"
	AccessScreen        = "screen"
)

var (
	errAccessKind = errors.New("computeruse: unknown permission")
	// ErrAppAccess reports that the user has not allowed control of one app.
	ErrAppAccess = fmt.Errorf("%w for this application", ErrHostAccess)
)

// Access says which permissions the operating system gives this app.
type Access struct {
	// Supported is false where computer use needs no such permission.
	Supported     bool `json:"supported"`
	Accessibility bool `json:"accessibility"`
	Screen        bool `json:"screen"`
	// App is the name the system lists this app under.
	App string `json:"app"`
	// ControlPage and ScreenPage are what this system calls the settings pages.
	ControlPage string `json:"controlPage"`
	ScreenPage  string `json:"screenPage"`
	// PerApp is true where the user can allow control of single apps. Then
	// Accessibility only says that at least one app may be allowed.
	PerApp bool `json:"perApp"`
	// Asked lists the permissions this app has requested before. The system
	// does not repeat its question after a refusal.
	Asked []string `json:"asked"`
	// Picture is true once the driver returned a test picture to this app.
	Picture bool `json:"picture"`
	// Ready is true while this launch can use the screen.
	Ready bool `json:"ready"`
}

// Missing lists the permissions that are still to be given.
func (a Access) Missing() []string {
	var missing []string
	if a.Supported && !a.Accessibility {
		missing = append(missing, AccessAccessibility)
	}
	if a.Supported && !a.Screen {
		missing = append(missing, AccessScreen)
	}
	return missing
}

// MissingPages names the settings pages of the missing permissions.
func (a Access) MissingPages() []string {
	names := map[string]string{AccessAccessibility: a.ControlPage, AccessScreen: a.ScreenPage}
	var pages []string
	for _, kind := range a.Missing() {
		pages = append(pages, names[kind])
	}
	return pages
}

// Explain tells an agent and the person what to do about missing permissions.
func (a Access) Explain() string {
	pages := a.MissingPages()
	if len(pages) == 0 {
		return "macOS did not let the app control the screen. The user can check it in Manifold under Settings, Reach, then reopen Manifold."
	}
	return fmt.Sprintf("macOS has not given %s the permission %s. Only the user can give it, in Manifold under Settings, Reach.", a.App, strings.Join(pages, " and "))
}

// ExplainApp tells what to do when only one application is not allowed.
func (a Access) ExplainApp(app string) string {
	return fmt.Sprintf("macOS does not let %s control %s yet. Only the user can allow it, with the button in this chat or in System Settings under %s.", a.App, app, a.ControlPage)
}

// pageNames gives the settings pages the names of one macOS version.
func pageNames(major, minor int) (control, screen string, perApp bool) {
	control, screen = "Accessibility", "Screen Recording"
	if major >= 15 {
		screen = "Screen & System Audio Recording"
	}
	switch {
	case major > 27 || major == 27 && minor >= 3:
		return "System & App Protection Override", screen, true
	case major == 27:
		control = "Device Control and Data Access"
	}
	return control, screen, false
}

// RequestAccess has the system ask the person for one permission. The system
// may show its question only the first time.
func RequestAccess(kind string) error {
	if !validAccess(kind) {
		return errAccessKind
	}
	requestAccess(kind)
	return nil
}

// OpenAccess opens the page of the system settings where a permission is given.
func OpenAccess(kind string) error {
	if !validAccess(kind) {
		return errAccessKind
	}
	if !openAccess(kind) {
		return errors.New("computeruse: the system settings did not open")
	}
	return nil
}

// AppAccess reports whether the system lets this app control one application.
// The answer can change at any time, so callers must not keep it.
func AppAccess(bundle string) bool {
	return bundlePattern.MatchString(bundle) && appTrusted(bundle, false)
}

// RequestAppAccess has the system ask the person about one application.
func RequestAppAccess(bundle string) error {
	if !bundlePattern.MatchString(bundle) || deniedBundle(bundle) {
		return ErrPrivacyDenied
	}
	appTrusted(bundle, true)
	return nil
}

func validAccess(kind string) bool {
	return kind == AccessAccessibility || kind == AccessScreen
}
