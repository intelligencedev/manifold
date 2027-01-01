package provider

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DataClass identifies a category of desktop data that may leave the process
// only when permitted by egress policy and any explicit exception grant.
type DataClass string

const (
	DataClassAXText   DataClass = "ax_text"
	DataClassPixels   DataClass = "pixels"
	DataClassLiterals DataClass = "literals"
)

var (
	// ErrEgressDenied reports an unapproved destination or missing data-class grant.
	ErrEgressDenied = errors.New("provider: egress destination denied")
	// ErrRedirectDenied reports an HTTP redirect rejected by egress policy.
	ErrRedirectDenied = errors.New("provider: HTTP redirects are disabled by egress policy")
)

// EgressGrant explicitly authorizes one non-loopback endpoint for a bound
// session, model, and set of data classes.
type EgressGrant struct {
	Endpoint       string
	Model          string
	SessionID      string
	AllowedClasses map[DataClass]bool
	ExpiresAt      time.Time
}

func cloneEgressGrant(g *EgressGrant) *EgressGrant {
	if g == nil {
		return nil
	}
	cp := *g
	if g.AllowedClasses != nil {
		cp.AllowedClasses = make(map[DataClass]bool, len(g.AllowedClasses))
		for k, v := range g.AllowedClasses {
			cp.AllowedClasses[k] = v
		}
	}
	return &cp
}

// EgressPolicy controls where inference requests and data classes may be sent.
// The zero value enforces loopback-only destinations with no redirects and no
// environment proxies.
type EgressPolicy struct {
	// Timeout bounds the HTTP request lifetime. Zero uses 2 minutes.
	Timeout time.Duration
	// Now overrides the clock for tests.
	Now func() time.Time
	// LookupIP overrides DNS resolution for tests.
	LookupIP func(ctx context.Context, host string) ([]net.IP, error)
}

// EgressContext supplies per-request egress authorization for desktop inference.
type EgressContext struct {
	Policy        EgressPolicy
	Grant         *EgressGrant
	GrantProvider func() *EgressGrant
	SessionID     string
	Classes       []DataClass
}

// ValidateEndpoint checks whether rawURL is permitted under default local-only
// rules or an explicit grant. It returns the canonical origin (scheme://host:port)
// and whether the endpoint resolved as a local loopback target.
func ValidateEndpoint(rawURL string, grant *EgressGrant, model, sessionID string, classes []DataClass, now time.Time) (origin string, local bool, err error) {
	origin, host, err := normalizeOrigin(rawURL)
	if err != nil {
		return "", false, fmt.Errorf("%w: %v", ErrEgressDenied, err)
	}
	if isLoopbackHost(host) {
		return origin, true, nil
	}

	if grant == nil {
		return "", false, fmt.Errorf("%w: non-loopback endpoint %s requires an explicit grant", ErrEgressDenied, origin)
	}
	if grant.ExpiresAt.IsZero() || !now.Before(grant.ExpiresAt) {
		return "", false, fmt.Errorf("%w: grant for %s expired", ErrEgressDenied, origin)
	}
	grantOrigin, _, err := normalizeOrigin(grant.Endpoint)
	if err != nil || grantOrigin != origin {
		return "", false, fmt.Errorf("%w: endpoint %s does not match grant endpoint", ErrEgressDenied, origin)
	}
	if grant.Model != model || grant.Model == "" {
		return "", false, fmt.Errorf("%w: model does not match grant", ErrEgressDenied)
	}
	if grant.SessionID != sessionID || grant.SessionID == "" {
		return "", false, fmt.Errorf("%w: session does not match grant", ErrEgressDenied)
	}
	for _, cls := range classes {
		if !grant.AllowedClasses[cls] {
			return "", false, fmt.Errorf("%w: data class %q is not permitted by grant", ErrEgressDenied, cls)
		}
	}
	return origin, false, nil
}

func normalizeOrigin(rawURL string) (origin string, host string, err error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", "", errors.New("invalid endpoint")
	}
	if u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ws" && u.Scheme != "wss" {
		return "", "", fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", "", errors.New("unexpected query or fragment")
	}
	if u.User != nil {
		return "", "", errors.New("credentials in URL are forbidden")
	}
	host = strings.ToLower(u.Hostname())
	if host == "" {
		return "", "", errors.New("missing host")
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" || u.Scheme == "wss" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return u.Scheme + "://" + net.JoinHostPort(host, port), host, nil
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

type requestScope struct {
	classes []DataClass
	grant   func() *EgressGrant
}
type requestScopeKey struct{}

type egressRoundTripper struct {
	approvedOrigin string
	local          bool
	nowFn          func() time.Time
	grantFn        func() *EgressGrant
	model          string
	sessionID      string
	classes        []DataClass
	base           *http.Transport
}

func (rt *egressRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, fmt.Errorf("%w: missing request URL", ErrEgressDenied)
	}
	reqOrigin, _, err := normalizeOrigin(req.URL.String())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrEgressDenied, err)
	}
	if reqOrigin != rt.approvedOrigin {
		return nil, fmt.Errorf("%w: request destination %s does not match approved origin %s", ErrEgressDenied, reqOrigin, rt.approvedOrigin)
	}
	// Revalidate destination, grant expiry, model, session and classes on EVERY request,
	// including requests sent over reused keep-alive connections.
	var grant *EgressGrant
	if rt.grantFn != nil {
		grant = rt.grantFn()
	}
	classes := rt.classes
	if scope, ok := req.Context().Value(requestScopeKey{}).(requestScope); ok {
		classes = append(append([]DataClass(nil), classes...), scope.classes...)
		if scope.grant != nil {
			if _, _, err := ValidateEndpoint(req.URL.String(), scope.grant(), rt.model, rt.sessionID, classes, rt.nowFn()); err != nil {
				return nil, err
			}
		}
	}
	if _, local, err := ValidateEndpoint(req.URL.String(), grant, rt.model, rt.sessionID, classes, rt.nowFn()); err != nil {
		return nil, err
	} else if local != rt.local {
		return nil, fmt.Errorf("%w: endpoint locality changed", ErrEgressDenied)
	}
	return rt.base.RoundTrip(req)
}

func (rt *egressRoundTripper) checkClassesAndOrigin(rawURL string, model, sessionID string, required []DataClass, overrideGrant *EgressGrant) error {
	reqOrigin, _, err := normalizeOrigin(rawURL)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrEgressDenied, err)
	}
	if reqOrigin != rt.approvedOrigin {
		return fmt.Errorf("%w: request destination %s does not match approved origin %s", ErrEgressDenied, reqOrigin, rt.approvedOrigin)
	}
	if model != rt.model || (!rt.local && (sessionID == "" || sessionID != rt.sessionID)) {
		return ErrEgressDenied
	}
	var grant *EgressGrant
	if rt.grantFn != nil {
		grant = rt.grantFn()
	}
	if overrideGrant != nil {
		if _, _, err := ValidateEndpoint(rawURL, overrideGrant, model, sessionID, required, rt.nowFn()); err != nil {
			return err
		}
	}
	_, local, err := ValidateEndpoint(rawURL, grant, model, sessionID, required, rt.nowFn())
	if err != nil {
		return err
	}
	if local != rt.local {
		return fmt.Errorf("%w: endpoint locality changed", ErrEgressDenied)
	}
	return nil
}

// IsRestrictedHTTPClient reports whether client enforces mandatory egress policy
// via egressRoundTripper on every request.
func IsRestrictedHTTPClient(client *http.Client) bool {
	if client == nil || client.Transport == nil {
		return false
	}
	_, ok := client.Transport.(*egressRoundTripper)
	return ok
}

// NewRestrictedHTTPClient returns an HTTP client bound to the validated
// destination. It disables HTTP redirects, ignores proxy environment variables,
// revalidates the approved origin and grant on every request, and re-checks the
// resolved destination IP at dial time to prevent DNS rebinding.
func NewRestrictedHTTPClient(rawURL string, policy EgressPolicy, grant *EgressGrant, model, sessionID string, classes []DataClass) (*http.Client, error) {
	snapshot := cloneEgressGrant(grant)
	var grantFn func() *EgressGrant
	if snapshot != nil {
		grantFn = func() *EgressGrant { return snapshot }
	}
	return NewRestrictedHTTPClientWithProvider(rawURL, policy, grantFn, model, sessionID, classes)
}

// NewRestrictedHTTPClientWithProvider is like NewRestrictedHTTPClient, calling
// grantFn on every request so revoked or replaced grants take effect immediately.
func NewRestrictedHTTPClientWithProvider(rawURL string, policy EgressPolicy, grantFn func() *EgressGrant, model, sessionID string, classes []DataClass) (*http.Client, error) {
	nowFn := policy.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	var initialGrant *EgressGrant
	if grantFn != nil {
		initialGrant = grantFn()
	}
	origin, local, err := ValidateEndpoint(rawURL, initialGrant, model, sessionID, classes, nowFn())
	if err != nil {
		return nil, err
	}
	timeout := policy.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	lookup := policy.LookupIP
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}
	}
	classesCopy := append([]DataClass(nil), classes...)
	tr := &http.Transport{
		Proxy:                 nil, // never follow HTTP_PROXY / HTTPS_PROXY env overrides
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext:           restrictedDialContext(lookup, local),
	}
	rt := &egressRoundTripper{
		approvedOrigin: origin,
		local:          local,
		nowFn:          nowFn,
		grantFn:        grantFn,
		model:          model,
		sessionID:      sessionID,
		classes:        classesCopy,
		base:           tr,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: rt,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return ErrRedirectDenied
		},
	}, nil
}

func restrictedDialContext(lookup func(context.Context, string) ([]net.IP, error), local bool) func(context.Context, string, string) (net.Conn, error) {
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid dial address", ErrEgressDenied)
		}
		var ips []net.IP
		if parsed := net.ParseIP(host); parsed != nil {
			ips = []net.IP{parsed}
		} else {
			ips, err = lookup(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, &net.DNSError{IsNotFound: true}
			}
		}
		var target net.IP
		for _, ip := range ips {
			if local {
				if !ip.IsLoopback() {
					return nil, fmt.Errorf("%w: local-only host resolved to non-loopback IP", ErrEgressDenied)
				}
				if target == nil {
					target = ip
				}
			} else if target == nil {
				target = ip
			}
		}
		if target == nil {
			return nil, fmt.Errorf("%w: no approved IP for destination", ErrEgressDenied)
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(target.String(), port))
	}
}
