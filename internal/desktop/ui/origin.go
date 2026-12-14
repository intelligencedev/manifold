package ui

import (
	"net/http"
	"strings"
)

// AppOrigin returns the origin the UI is served from on goos. The webview keys
// saved UI data by origin, so this must never change. It is the Wails v2
// default, which on macOS differs from the Wails v3 one.
func AppOrigin(goos string) string {
	switch goos {
	case "windows":
		return "http://wails.localhost"
	case "darwin":
		return "wails://wails"
	default:
		return "wails://localhost"
	}
}

// RequireOrigin refuses requests from any document but the app's own. The
// webview's internal server answers native calls and adds the backend token to
// what it forwards. Wails does not check who asks.
func RequireOrigin(origin string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if !sameOrigin(request.Header, origin) {
				http.Error(response, http.StatusText(http.StatusForbidden), http.StatusForbidden)
				return
			}
			next.ServeHTTP(response, request)
		})
	}
}

// sameOrigin accepts a request without an Origin header because webviews omit
// it for navigation and for same-origin reads.
func sameOrigin(header http.Header, origin string) bool {
	if got := header.Get("Origin"); got != "" {
		return strings.EqualFold(got, origin)
	}
	switch header.Get("Sec-Fetch-Site") {
	case "cross-site", "same-site":
		return false
	default:
		return true
	}
}
