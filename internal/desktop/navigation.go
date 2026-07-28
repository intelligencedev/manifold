package desktop

import (
	"context"
	"net/url"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const desktopDeepLinkEvent = "manifold:deep-link"

var desktopDeepLinkRoutes = map[string]struct{}{
	"/beliefs":                {},
	"/chat":                   {},
	"/codeqa":                 {},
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
	"/specialists":            {},
}

type desktopNavigationEventEmitter func(context.Context, string, ...interface{})

// DesktopNavigation validates and delivers manifold:// links to the shared UI.
type DesktopNavigation struct {
	mu            sync.Mutex
	ctx           context.Context
	frontendReady bool
	pendingRoute  string
	emitEvent     desktopNavigationEventEmitter
}

// NewDesktopNavigation constructs the desktop deep-link bridge.
func NewDesktopNavigation() *DesktopNavigation {
	return &DesktopNavigation{emitEvent: runtime.EventsEmit}
}

// Startup attaches the Wails context and delivers a link that arrived after
// the frontend declared itself ready but before the native window started.
func (n *DesktopNavigation) Startup(ctx context.Context) {
	n.mu.Lock()
	n.ctx = ctx
	ready := n.frontendReady
	route := n.pendingRoute
	if ready && route != "" {
		n.pendingRoute = ""
	}
	n.mu.Unlock()
	if ready && route != "" {
		n.emitEvent(ctx, desktopDeepLinkEvent, route)
	}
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
	n.mu.Lock()
	if !n.frontendReady || n.ctx == nil {
		n.pendingRoute = route
		n.mu.Unlock()
		return true
	}
	ctx := n.ctx
	n.mu.Unlock()
	n.emitEvent(ctx, desktopDeepLinkEvent, route)
	return true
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
