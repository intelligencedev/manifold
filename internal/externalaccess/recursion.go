package externalaccess

import (
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"manifold/internal/control"
)

// ValidateNotSelfMCP prevents self-recursion by rejecting any upstream MCP server
// pointing back at Manifold's own external listener or invoking the `Manifold mcp` stdio bridge.
func ValidateNotSelfMCP(rawURL, command string, args []string, ownPort int) error {
	if uStr := strings.TrimSpace(rawURL); uStr != "" && ownPort > 0 {
		if u, err := url.Parse(uStr); err == nil {
			host := strings.ToLower(u.Hostname())
			portStr := u.Port()
			if portStr == "" {
				if u.Scheme == "http" {
					portStr = "80"
				} else if u.Scheme == "https" {
					portStr = "443"
				}
			}
			isLocal := host == "127.0.0.1" || host == "localhost" || host == "::1" || host == "0.0.0.0"
			if !isLocal {
				if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
					isLocal = true
				}
			}
			if isLocal && portStr == strconv.Itoa(ownPort) {
				return control.NewError(control.CodeValidationFailed, "cannot register Manifold's own external MCP endpoint as an upstream server (self-recursion blocked)", nil)
			}
		}
	}

	if cmd := strings.TrimSpace(command); cmd != "" {
		base := strings.ToLower(filepath.Base(cmd))
		isManifoldBin := base == "manifold" || base == "manifold.exe" || base == "manifold-desktop" || base == "manifold-desktop.exe"
		if isManifoldBin {
			for _, arg := range args {
				if strings.EqualFold(strings.TrimSpace(arg), "mcp") {
					return control.NewError(control.CodeValidationFailed, "cannot register Manifold's own stdio MCP bridge as an upstream server (self-recursion blocked)", nil)
				}
			}
		}
	}
	return nil
}

// CanonicalOrigin extracts `scheme://host[:port]` from a raw endpoint URL for secret destination binding.
func CanonicalOrigin(rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", control.NewError(control.CodeValidationFailed, "invalid destination URL", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", control.NewError(control.CodeValidationFailed, "destination URL must use http or https", nil)
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return scheme + "://" + host + ":" + port, nil
	}
	return scheme + "://" + host, nil
}
