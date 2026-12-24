package mcpbridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const (
	// DefaultEndpoint is the default local Streamable HTTP MCP endpoint.
	DefaultEndpoint = "http://127.0.0.1:41900/mcp"
	// EnvEndpoint overrides the target MCP Streamable HTTP endpoint.
	EnvEndpoint = "MANIFOLD_API_URL"
	// EnvToken supplies the opaque Manifold bearer credential.
	EnvToken = "MANIFOLD_API_TOKEN"
)

// Config controls one stateless stdio-to-Streamable-HTTP bridge invocation.
type Config struct {
	Endpoint string
	Token    string
	Timeout  time.Duration
}

// RunCommand dispatches `Manifold mcp` early in process startup before profile locking,
// Wails initialization, or environment stripping.
func RunCommand(args []string, stdin io.ReadCloser, stdout io.WriteCloser, stderr io.Writer) (bool, int) {
	if len(args) == 0 || args[0] != "mcp" {
		return false, 0
	}
	cfg, err := parseArgsAndEnv(args[1:], os.Getenv)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "manifold mcp: %v\n", err)
		return true, 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := Serve(ctx, cfg, stdin, stdout); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) {
			return true, 0
		}
		_, _ = fmt.Fprintf(stderr, "manifold mcp: %v\n", err)
		return true, 1
	}
	return true, 0
}

func parseArgsAndEnv(args []string, getenv func(string) string) (Config, error) {
	endpoint := strings.TrimSpace(getenv(EnvEndpoint))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--token" || strings.HasPrefix(arg, "--token="):
			return Config{}, errors.New("refusing token on command line; set " + EnvToken + " in the environment instead")
		case arg == "--url" && i+1 < len(args):
			i++
			endpoint = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--url="):
			endpoint = strings.TrimSpace(strings.TrimPrefix(arg, "--url="))
		case arg == "--help" || arg == "-h":
			return Config{}, errors.New("usage: Manifold mcp [--url http://127.0.0.1:41900/mcp] (requires " + EnvToken + " env var)")
		default:
			return Config{}, fmt.Errorf("unknown argument %q", arg)
		}
	}
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	if err := validateEndpoint(endpoint); err != nil {
		return Config{}, err
	}
	token := strings.TrimSpace(getenv(EnvToken))
	if token == "" {
		return Config{}, errors.New(EnvToken + " environment variable is required")
	}
	return Config{
		Endpoint: endpoint,
		Token:    token,
		Timeout:  15 * time.Second,
	}, nil
}

func validateEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return errors.New("endpoint must be an http://127.0.0.1:<port>/mcp loopback URL")
	}
	host := strings.ToLower(u.Hostname())
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return errors.New("endpoint must target loopback (127.0.0.1, localhost, or ::1)")
	}
	if u.User != nil {
		return errors.New("endpoint must not embed credentials")
	}
	return nil
}

type bearerRoundTripper struct {
	base  http.RoundTripper
	token string
}

func (b bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	clone.Header.Del("Origin")
	return b.base.RoundTrip(clone)
}

// newBridgeHTTPClient builds a strict HTTP client with redirects and environment proxies disabled.
func newBridgeHTTPClient(token string) *http.Client {
	transport := &http.Transport{
		Proxy:                 nil, // Explicitly ignore HTTP_PROXY/HTTPS_PROXY for authenticated local bridge traffic.
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          4,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return &http.Client{
		Transport: bearerRoundTripper{base: transport, token: token},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
