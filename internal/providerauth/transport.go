package providerauth

import (
	"io"
	"net/http"

	"manifold/internal/credentials"
)

// Transport injects OAuth credentials without modifying the caller's request.
type Transport struct {
	Base     http.RoundTripper
	Source   *TokenSource
	Decorate func(*http.Request, credentials.Credential)
}

func (t *Transport) base() http.RoundTripper {
	if t.Base != nil {
		return t.Base
	}
	return http.DefaultTransport
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	cred, err := t.Source.Credential(req.Context())
	if err != nil {
		return nil, err
	}
	first := req.Clone(req.Context())
	t.Decorate(first, cred)
	resp, err := t.base().RoundTrip(first)
	if err != nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	if req.Body != nil && req.GetBody == nil {
		return resp, nil
	}
	fresh, refreshErr := t.Source.retry(req.Context(), cred)
	if refreshErr != nil {
		return resp, nil
	}
	retry := req.Clone(req.Context())
	if req.GetBody != nil {
		body, bodyErr := req.GetBody()
		if bodyErr != nil {
			return resp, nil
		}
		retry.Body = body
	}
	drainAndClose(resp)
	t.Decorate(retry, fresh)
	return t.base().RoundTrip(retry)
}

func drainAndClose(resp *http.Response) {
	if resp != nil && resp.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 32<<10))
		_ = resp.Body.Close()
	}
}

// Both token exchanges and account requests have fixed destinations.
// Redirects can replay a POST body or cause the transport to decorate a
// request for a different origin. Keep the caller's client unchanged.
func providerClient(base *http.Client) *http.Client {
	if base == nil {
		base = http.DefaultClient
	}
	client := *base
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}
