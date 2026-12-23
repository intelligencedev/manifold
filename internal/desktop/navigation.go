package desktop

import (
	"net/url"
	"strings"
	"sync"
)

const (
	desktopDeepLinkEvent = "manifold:deep-link"
	chatRoute            = "/chat"
)

var desktopDeepLinkRoutes = map[string]struct{}{
	"/beliefs":                {},
	chatRoute:                 {},
	"/durable":                {},
	"/flow":                   {},
	"/overview":               {},
	"/playground/datasets":    {},
	"/playground/experiments": {},
	"/playground/prompts":     {},
	"/projects":               {},
	"/pulse":                  {},
	"/realtime":               {},
	"/settings":               {},
	"/agents":                 {},
}

// EventEmitter sends a named event to the UI.
type EventEmitter func(name string, data ...any) bool

// DesktopNavigation validates and delivers manifold:// links to the shared UI.
type DesktopNavigation struct {
	mu            sync.Mutex
	frontendReady bool
	pendingRoute  string
	emit          EventEmitter
}

// NewDesktopNavigation constructs the desktop deep-link bridge.
func NewDesktopNavigation(emit EventEmitter) *DesktopNavigation {
	return &DesktopNavigation{emit: emit}
}

// FrontendReady marks Vue ready for native events and returns any route that
// arrived during process startup.
func (n *DesktopNavigation) FrontendReady() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.frontendReady = true
	route := n.pendingRoute
	n.pendingRoute = ""
	return route
}

// OpenURL accepts only allowlisted manifold:// application routes. Links that
// arrive before Vue is ready are retained for FrontendReady to consume.
func (n *DesktopNavigation) OpenURL(rawURL string) bool {
	route, ok := DeepLinkRoute(rawURL)
	if !ok {
		return false
	}
	n.open(route)
	return true
}

// ShowChat opens one chat, now or as soon as Vue is ready. It is a function,
// because the UI can call the methods of a service.
func ShowChat(n *DesktopNavigation, sessionID string) {
	n.open(chatRoute + "?" + url.Values{"session": {sessionID}}.Encode())
}

// open shows an allowlisted route now, or as soon as Vue is ready.
func (n *DesktopNavigation) open(route string) {
	n.mu.Lock()
	ready := n.frontendReady
	if !ready {
		n.pendingRoute = route
	}
	n.mu.Unlock()
	if ready {
		n.emit(desktopDeepLinkEvent, route)
	}
}

// DeepLinkRoute converts an allowlisted manifold:// URL into an internal Vue
// route. Query strings, fragments, credentials, ports, and encoded paths are
// rejected so deep links cannot smuggle arbitrary navigation payloads.
func DeepLinkRoute(rawURL string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(parsed.Scheme, "manifold") {
		return "", false
	}
	if parsed.Opaque != "" || parsed.User != nil || parsed.Port() != "" ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.RawPath != "" {
		return "", false
	}
	host := strings.ToLower(parsed.Hostname())
	if parsed.Host != "" && host == "" {
		return "", false
	}
	route := parsed.Path
	if host != "" {
		route = "/" + host + parsed.Path
	}
	if len(route) > 1 {
		route = strings.TrimSuffix(route, "/")
	}
	_, ok := desktopDeepLinkRoutes[route]
	if !ok {
		return "", false
	}
	return route, true
}
