package desktop

import (
	"context"
	"testing"
)

func TestDeepLinkRoute(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		rawURL  string
		route   string
		allowed bool
	}{
		{name: "host route", rawURL: "manifold://chat", route: "/chat", allowed: true},
		{name: "path route", rawURL: "manifold:///projects", route: "/projects", allowed: true},
		{name: "nested route", rawURL: "manifold://playground/datasets", route: "/playground/datasets", allowed: true},
		{name: "trailing slash", rawURL: "manifold://settings/", route: "/settings", allowed: true},
		{name: "other scheme", rawURL: "https://example.com/chat"},
		{name: "unknown route", rawURL: "manifold://admin"},
		{name: "query", rawURL: "manifold://chat?session=secret"},
		{name: "fragment", rawURL: "manifold://chat#secret"},
		{name: "credentials", rawURL: "manifold://user@example.com/chat"},
		{name: "port", rawURL: "manifold://chat:32180"},
		{name: "encoded path", rawURL: "manifold://playground/%64atasets"},
		{name: "opaque URL", rawURL: "manifold:chat"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			route, allowed := DeepLinkRoute(test.rawURL)
			if route != test.route || allowed != test.allowed {
				t.Fatalf("DeepLinkRoute(%q) = %q, %t; want %q, %t", test.rawURL, route, allowed, test.route, test.allowed)
			}
		})
	}
}

func TestDesktopNavigationQueuesColdStartLink(t *testing.T) {
	t.Parallel()
	navigation := NewDesktopNavigation()
	navigation.emitEvent = func(context.Context, string, ...interface{}) {
		t.Fatal("cold-start links must wait until the frontend is ready")
	}

	if !navigation.OpenURL("manifold://projects") {
		t.Fatal("OpenURL() rejected an allowlisted link")
	}
	navigation.Startup(context.Background())
	if route := navigation.FrontendReady(); route != "/projects" {
		t.Fatalf("FrontendReady() = %q, want /projects", route)
	}
	if route := navigation.FrontendReady(); route != "" {
		t.Fatalf("second FrontendReady() = %q, want empty", route)
	}
}

func TestDesktopNavigationEmitsRunningLink(t *testing.T) {
	t.Parallel()
	navigation := NewDesktopNavigation()
	var emittedRoute string
	navigation.emitEvent = func(_ context.Context, eventName string, data ...interface{}) {
		if eventName != desktopDeepLinkEvent || len(data) != 1 {
			t.Fatalf("event = %q, %#v", eventName, data)
		}
		emittedRoute = data[0].(string)
	}
	navigation.Startup(context.Background())
	if route := navigation.FrontendReady(); route != "" {
		t.Fatalf("FrontendReady() = %q, want empty", route)
	}

	if !navigation.OpenURL("manifold://settings") {
		t.Fatal("OpenURL() rejected an allowlisted link")
	}
	if emittedRoute != "/settings" {
		t.Fatalf("emitted route = %q, want /settings", emittedRoute)
	}
	if navigation.OpenURL("https://example.com") {
		t.Fatal("OpenURL() accepted an external URL")
	}
}
