package computeruse

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var (
	// ErrInstruction reports an invalid or protected application/task request.
	ErrInstruction = errors.New("unsupported desktop instruction")
	// ErrHostAccess reports missing macOS Accessibility or Screen Recording permissions.
	ErrHostAccess = errors.New("computeruse: live host permission unavailable")
	// ErrTakeover reports physical user input on the target application.
	ErrTakeover = errors.New("physical input detected")
	// ErrNoWindow reports that the target app has no usable window yet.
	ErrNoWindow = errors.New("no eligible application window")
	// ErrMismatch reports ambiguous or mismatched application/process identity.
	ErrMismatch = errors.New("application identity mismatch")
	// ErrPrivacyDenied reports a blocked application bundle.
	ErrPrivacyDenied = errors.New("computeruse: target denied by privacy policy")
	// ErrBackgroundUnavailable reports that the app refused background delivery.
	ErrBackgroundUnavailable = errors.New("the app refused background control; no foreground fallback")
)

var bundlePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*(\.[A-Za-z0-9-]+)+$`)

// TaskScope holds the resolved application bundle and original natural-language goal.
type TaskScope struct {
	App    string
	Bundle string
	Goal   string
}

// ResolveApp maps a macOS application name or bundle identifier to its bundle ID.
// Task text never participates in application lookup.
func ResolveApp(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 255 || strings.ContainsAny(name, ":\x00\r\n") {
		return "", fmt.Errorf("%w: invalid application name", ErrInstruction)
	}
	bundle := runningBundle(name)
	if bundle == "" && bundlePattern.MatchString(name) {
		bundle = name
	}
	if !bundlePattern.MatchString(bundle) {
		return "", fmt.Errorf("%w: could not resolve one application by name. Supply its exact macOS application name or bundle ID", ErrInstruction)
	}
	if deniedBundle(bundle) {
		return "", fmt.Errorf("%w: protected application", ErrInstruction)
	}
	return bundle, nil
}

// ParseTask parses "App: natural language task" into a resolved TaskScope.
func ParseTask(request string) (*TaskScope, error) {
	goal := strings.TrimSpace(request)
	app, task, ok := strings.Cut(goal, ":")
	if !ok || strings.TrimSpace(app) == "" || strings.TrimSpace(task) == "" || strings.ContainsRune(goal, 0) {
		return nil, fmt.Errorf("%w: provide an application and a nonempty task", ErrInstruction)
	}
	bundle, err := ResolveApp(app)
	if err != nil {
		return nil, err
	}
	return &TaskScope{
		App:    strings.TrimSpace(app),
		Bundle: bundle,
		Goal:   goal,
	}, nil
}

// IsWebHandler reports whether the installed application advertises http and https URL support.
func IsWebHandler(bundle string) bool {
	return webHandler(bundle)
}

func validateWebURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 || strings.ContainsAny(raw, " \t\n\r\\") {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && u.Hostname() != ""
}

func isAllowedAppleAppPath(path string) bool {
	return strings.HasPrefix(path, "/System/") ||
		strings.HasPrefix(path, "/Applications/")
}
