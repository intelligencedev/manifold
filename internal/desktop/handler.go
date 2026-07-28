package desktop

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"manifold/internal/desktopauth"
	"manifold/internal/webui"
)

// Options configures the native asset server and its private backend proxy.
type Options struct {
	BackendURL  string
	AccessToken string
}

var backendPathPrefixes = []string{
	"/agent/",
	"/api/",
	"/api-docs/",
	"/audio/",
	"/auth/",
	"/debug/",
	"/v1/",
}

var backendPaths = map[string]struct{}{
	"/api-docs":     {},
	"/healthz":      {},
	"/openapi.json": {},
	"/readyz":       {},
	"/stt":          {},
	"/tts":          {},
}

// NewHandler serves the shared frontend and forwards backend requests to an
// existing Manifold server. The backend remains the authority for API, auth,
// streaming, and media behavior.
func NewHandler(opts Options) (http.Handler, error) {
	target, err := url.Parse(opts.BackendURL)
	if err != nil {
		return nil, fmt.Errorf("desktop: parse backend URL: %w", err)
	}
	if target.Scheme != "http" && target.Scheme != "https" {
		return nil, fmt.Errorf("desktop: backend URL must use http or https")
	}
	if target.Host == "" {
		return nil, fmt.Errorf("desktop: backend URL is missing a host")
	}

	frontend := http.NewServeMux()
	if err := webui.RegisterFrontend(frontend, webui.Options{DocumentHost: "desktop"}); err != nil {
		return nil, fmt.Errorf("desktop: register frontend: %w", err)
	}

	proxy := httputil.NewSingleHostReverseProxy(target)
	originalDirector := proxy.Director
	proxy.Director = func(request *http.Request) {
		originalDirector(request)
		request.Host = target.Host
		if opts.AccessToken != "" {
			request.Header.Set(desktopauth.HeaderName, opts.AccessToken)
		}
	}
	proxy.ErrorHandler = func(response http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(response, "Manifold backend is unavailable at "+target.String(), http.StatusBadGateway)
	}

	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if isBackendPath(request.URL.Path) {
			proxy.ServeHTTP(response, request)
			return
		}
		frontend.ServeHTTP(response, request)
	}), nil
}

func isBackendPath(path string) bool {
	if _, ok := backendPaths[path]; ok {
		return true
	}
	for _, prefix := range backendPathPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}
