// Package desktopdiscovery owns the runtime discovery contract between a running
// Manifold desktop process and external agents / internal self-call tools.
//
// The desktop app writes a small JSON file (~/.manifold/desktop-api.json) that
// records the live loopback endpoint and the process-local access token. Clients
// read that file lazily so they always hit the correct ephemeral port and attach
// the correct X-Manifold-Desktop-Token header.
package desktopdiscovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/profile"
)

// DiscoveryFileName is the fixed name of the discovery file under ~/.manifold.
const DiscoveryFileName = "desktop-api.json"

// FallbackBaseURL is used only when no explicit override and no live discovery
// file exist (non-desktop / unauthenticated servers bound to the preferred port).
var FallbackBaseURL = "http://127.0.0.1:" + strconv.Itoa(config.PreferPort)

// Discovery mirrors the JSON payload written by the desktop process.
type Discovery struct {
	PID     int    `json:"pid"`
	BaseURL string `json:"base_url"`
	Token   string `json:"token"`
}

// EnvOverride returns the explicit MANIFOLD_DESKTOP_BACKEND_URL when set.
func EnvOverride() string {
	if profile.Isolated() {
		return ""
	}
	return strings.TrimSpace(os.Getenv("MANIFOLD_DESKTOP_BACKEND_URL"))
}

// DiscoveryFilePath returns the absolute path to the discovery file, or "" when
// the home directory is unavailable.
func DiscoveryFilePath() string {
	dir, err := config.DefaultConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, DiscoveryFileName)
}

// Write persists the discovery record atomically (temp file + rename) with
// owner-only permissions (0600), so readers never observe a partial blob and
// the token never leaks to other users on the host.
func Write(baseURL, token string) error {
	path := DiscoveryFilePath()
	if path == "" {
		return fmt.Errorf("desktop discovery: home directory unavailable")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("desktop discovery: create directory: %w", err)
	}

	rec := Discovery{PID: os.Getpid(), BaseURL: baseURL, Token: token}
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("desktop discovery: marshal: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".desktop-api-*.tmp")
	if err != nil {
		return fmt.Errorf("desktop discovery: create temp: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("desktop discovery: chmod temp: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("desktop discovery: write temp: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("desktop discovery: sync temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("desktop discovery: close temp: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("desktop discovery: rename: %w", err)
	}
	return nil
}

// Remove deletes the discovery file on graceful shutdown so stale data does not
// outlive the owning process. It leaves a record published by another process
// alone. Absence is not an error.
func Remove() error {
	path := DiscoveryFilePath()
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var rec Discovery
	if err := json.Unmarshal(data, &rec); err == nil && rec.PID != os.Getpid() {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// load reads the discovery file and validates that the recorded process is still
// alive, so a leftover file from a crashed run never points clients at a dead
// port/token.
func load() (Discovery, bool) {
	path := DiscoveryFilePath()
	if path == "" {
		return Discovery{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Discovery{}, false
	}
	var rec Discovery
	if err := json.Unmarshal(data, &rec); err != nil {
		return Discovery{}, false
	}
	if rec.BaseURL == "" {
		return Discovery{}, false
	}
	if rec.PID > 0 && !pidAlive(rec.PID) {
		return Discovery{}, false
	}
	if rec.PID <= 0 {
		return Discovery{}, false
	}
	return rec, true
}

func pidAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	// Signal 0 performs a liveness/accessibility probe without sending a signal.
	if err := process.Signal(syscall.Signal(0)); err != nil {
		if errors.Is(err, os.ErrProcessDone) {
			return false
		}
		if errors.Is(err, syscall.EPERM) {
			return true
		}
		return false
	}
	return true
}

// Resolver provides lazy, per-request resolution of the desktop API base URL and
// a token-injecting HTTP client. Resolution order:
//  1. MANIFOLD_DESKTOP_BACKEND_URL (explicit override, unauthenticated).
//  2. ~/.manifold/desktop-api.json (live pid match).
//  3. FallbackBaseURL (non-desktop unauthenticated path).
type Resolver struct {
	baseClient *http.Client
	// tokenOverride, when non-empty, is the explicit process-local desktop token
	// injected instead of relying on file-based discovery (kept in memory only).
	tokenOverride string
	// baseOverride, when non-empty, overrides the resolved base URL.
	baseOverride string
}

// NewResolver returns a Resolver that proxies requests through baseClient (or the
// default client) while injecting the desktop token when one is available.
func NewResolver(baseClient *http.Client) *Resolver {
	if baseClient == nil {
		baseClient = http.DefaultClient
	}
	return &Resolver{baseClient: baseClient}
}

// WithToken returns a copy of r that injects token on every request. This keeps
// the process-local token in memory only and never persists it.
func (r *Resolver) WithToken(token string) *Resolver {
	c := *r
	c.tokenOverride = token
	return &c
}

// WithBaseURL returns a copy of r that always resolves to baseURL.
func (r *Resolver) WithBaseURL(baseURL string) *Resolver {
	c := *r
	c.baseOverride = baseURL
	return &c
}

// resolve returns the live endpoint and token, or (fallback, "") when nothing is
// discoverable.
func (r *Resolver) resolve() (baseURL, token string, ok bool) {
	if r.baseOverride != "" {
		return r.baseOverride, r.tokenOverride, r.baseOverride != ""
	}
	if env := EnvOverride(); env != "" {
		return env, r.tokenOverride, true
	}
	if rec, found := load(); found {
		return rec.BaseURL, rec.Token, true
	}
	return FallbackBaseURL, r.tokenOverride, false
}

// BaseURL returns the live backend URL at call time.
func (r *Resolver) BaseURL() string {
	baseURL, _, _ := r.resolve()
	return baseURL
}

// Token returns the live desktop token at call time ("" when unauthenticated).
func (r *Resolver) Token() string {
	_, token, _ := r.resolve()
	return token
}

// Client returns a copy of the underlying client whose transport injects the
// desktop token on every request, so self-calls authenticate automatically.
func (r *Resolver) Client() *http.Client {
	return &http.Client{
		Transport: r.Transport(),
		Timeout:   r.baseClient.Timeout,
	}
}

// Transport returns a RoundTripper that layers desktop-token injection on top of
// the underlying client transport.
func (r *Resolver) Transport() http.RoundTripper {
	base := r.baseClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if token := r.Token(); token != "" {
			req.Header.Set(desktopauth.HeaderName, token)
		}
		return base.RoundTrip(req)
	})
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
