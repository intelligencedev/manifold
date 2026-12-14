package agentd

import (
	"context"
	"errors"
	"manifold/internal/config"
	llmpkg "manifold/internal/llm"
	llmproviders "manifold/internal/llm/providers"
	"net/http"
	"sync/atomic"
)

// buildProvider constructs a run-specific override. Primary and
// override clients share the OAuth manager.
func (a *app) buildProvider(cfg config.LLMClientConfig) (llmpkg.Provider, error) {
	return llmproviders.BuildWithAuth(cfg, a.httpClient, a.providerAuth)
}

// Each published primary has its own observation. Requests still finishing on
// an old client cannot make its replacement appear unavailable. A launch
// starts without a reachability sample and never probes a provider for status.
type primaryConnection struct {
	base     http.RoundTripper
	degraded atomic.Bool
}

func (c *primaryConnection) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.base.RoundTrip(r)
	switch {
	case errors.Is(r.Context().Err(), context.Canceled), errors.Is(err, context.Canceled):
	case err != nil, resp == nil:
		c.degraded.Store(true)
	case resp.StatusCode >= 500, resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode == http.StatusRequestTimeout:
		c.degraded.Store(true)
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		c.degraded.Store(false)
	}
	return resp, err
}

func buildPrimary(cfg config.LLMClientConfig, base *http.Client, auth llmproviders.AuthResolver) (llmpkg.Provider, *primaryConnection, error) {
	client := http.Client{}
	if base != nil {
		client = *base
	}
	if client.Transport == nil {
		client.Transport = http.DefaultTransport
	}
	connection := &primaryConnection{base: client.Transport}
	client.Transport = connection
	provider, err := llmproviders.BuildWithAuth(cfg, &client, auth)
	if err != nil {
		return nil, nil, err
	}
	return provider, connection, nil
}
