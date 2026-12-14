package providerauth

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"manifold/internal/credentials"

	"github.com/stretchr/testify/require"
)

const fixtureAccount = "fixture-account"

func loginFixture(t *testing.T, exchange func(context.Context) (credentials.Credential, error)) (*Manager, *memoryStore) {
	t.Helper()
	// This fixture is serial because the descriptors are process-wide.
	registerDescriptor(Descriptor{Provider: fixtureAccount, AuthorizeURL: "https://example.invalid/authorize", CallbackPorts: []int{0}, CallbackPath: "/callback",
		Exchange: func(ctx context.Context, _ *http.Client, code, verifier, redirect, state string) (credentials.Credential, error) {
			if code != "fixture" || verifier == "" || redirect == "" || state == "" {
				return credentials.Credential{}, errors.New("invalid exchange")
			}
			return exchange(ctx)
		}})
	t.Cleanup(func() { delete(descriptors, fixtureAccount) })
	store := &memoryStore{creds: map[string]credentials.Credential{}}
	return NewManager(store), store
}

func startFixture(t *testing.T, m *Manager, ctx context.Context) *loginFlow {
	t.Helper()
	login, err := m.StartLogin(ctx, fixtureAccount)
	require.NoError(t, err)
	t.Cleanup(func() { _ = m.CancelLogin(login.ID) })
	auth, err := url.Parse(login.AuthURL)
	require.NoError(t, err)
	require.Equal(t, login.RedirectURI, auth.Query().Get("redirect_uri"))
	require.Equal(t, "S256", auth.Query().Get("code_challenge_method"))
	require.NotEmpty(t, auth.Query().Get("code_challenge"))
	m.mu.Lock()
	defer m.mu.Unlock()
	flow := m.flows[login.ID]
	require.Equal(t, flow.state, auth.Query().Get("state"))
	return flow
}

func TestLoginLifetime(t *testing.T) {
	m, _ := loginFixture(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	flow := startFixture(t, m, ctx)
	cancel()
	require.Eventually(t, func() bool {
		state, err := m.LoginStatus(flow.ID)
		return err == nil && state.State == "error"
	}, time.Second, time.Millisecond)
	_, err := m.StartLogin(ctx, fixtureAccount)
	require.ErrorIs(t, err, context.Canceled)
	require.Error(t, m.CancelLogin("unknown"))
	_, err = m.LoginStatus("unknown")
	require.Error(t, err)
}

func TestLoginCancellationDuringExchange(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	m, store := loginFixture(t, func(context.Context) (credentials.Credential, error) {
		close(started)
		<-release
		return credentials.Credential{Kind: credentials.KindOAuth, AccessToken: "late"}, nil
	})
	flow := startFixture(t, m, t.Context())
	req := httptest.NewRequest("GET", "/callback?code=fixture&state="+flow.state, nil)
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); m.loopbackHandler(flow).ServeHTTP(w, req) }()
	<-started
	err := m.CancelLogin(flow.ID)
	close(release)
	<-done
	require.NoError(t, err)
	_, found, err := store.LoadCredential(fixtureAccount)
	require.NoError(t, err)
	require.False(t, found)
	require.NotEqual(t, http.StatusOK, w.Code)
}

func TestLoginSafeFailure(t *testing.T) {
	m, _ := loginFixture(t, func(context.Context) (credentials.Credential, error) {
		return credentials.Credential{}, errors.New("sensitive-value")
	})
	for _, q := range []string{"error=denied&error_description=sensitive-value", "code=fixture"} {
		flow := startFixture(t, m, t.Context())
		w := httptest.NewRecorder()
		m.loopbackHandler(flow).ServeHTTP(w, httptest.NewRequest("GET", "/callback?state="+flow.state+"&"+q, nil))
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.NotContains(t, w.Body.String(), "sensitive-value")
		require.Eventually(t, func() bool { state, _ := m.LoginStatus(flow.ID); return state.State == "error" }, time.Second, time.Millisecond)
		state, err := m.LoginStatus(flow.ID)
		require.NoError(t, err)
		require.NotContains(t, state.Error, "sensitive-value")
	}
}

func TestLoginLoopbackOnce(t *testing.T) {
	var saves atomic.Int32
	m, store := loginFixture(t, func(context.Context) (credentials.Credential, error) {
		saves.Add(1)
		return credentials.Credential{Kind: credentials.KindOAuth, AccessToken: "private", Email: "fixture@example.invalid"}, nil
	})
	old := startFixture(t, m, t.Context())
	d := descriptors[fixtureAccount]
	d.CallbackPorts = []int{old.listener.Addr().(*net.TCPAddr).Port}
	registerDescriptor(d)
	flow := startFixture(t, m, t.Context())
	require.Equal(t, old.RedirectURI, flow.RedirectURI)
	_, err := m.LoginStatus(old.ID)
	require.Error(t, err)
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	callback := "http://" + flow.listener.Addr().String() + "/callback?code=fixture&state="
	for _, tc := range []struct {
		state  string
		status int
	}{{"wrong", http.StatusBadRequest}, {flow.state, http.StatusOK}} {
		resp, err := client.Get(callback + tc.state)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		require.NoError(t, err)
		require.Equal(t, tc.status, resp.StatusCode)
		require.NotContains(t, string(body), "private")
		require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	}
	w := httptest.NewRecorder()
	m.loopbackHandler(flow).ServeHTTP(w, httptest.NewRequest("GET", callback+flow.state, nil))
	require.Equal(t, http.StatusConflict, w.Code)
	require.EqualValues(t, 1, saves.Load())
	state, err := m.LoginStatus(flow.ID)
	require.NoError(t, err)
	require.Equal(t, "complete", state.State)
	require.True(t, state.Status.SignedIn)
	require.Equal(t, "fixture@example.invalid", state.Status.Email)
	cred, found, err := store.LoadCredential(fixtureAccount)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "private", cred.AccessToken)
}

func TestLoginDeadline(t *testing.T) {
	m, _ := loginFixture(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	flow := startFixture(t, m, ctx)
	require.Eventually(t, func() bool {
		state, err := m.LoginStatus(flow.ID)
		return err == nil && state.State == "expired"
	}, 2*time.Second, time.Millisecond)
}

func (s *memoryStore) DeleteCredential(provider string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.creds, provider)
	return nil
}

func TestSignOutDuringRefresh(t *testing.T) {
	m, store := loginFixture(t, nil)
	started, release := make(chan struct{}), make(chan struct{})
	d := descriptors[fixtureAccount]
	d.Refresh = func(context.Context, *http.Client, credentials.Credential) (credentials.Credential, error) {
		close(started)
		<-release
		return credentials.Credential{Kind: credentials.KindOAuth, AccessToken: "late", ExpiresAt: time.Now().Add(time.Hour)}, nil
	}
	registerDescriptor(d)
	require.NoError(t, store.SaveCredential(fixtureAccount, credentials.Credential{
		Kind: credentials.KindOAuth, AccessToken: "expired", RefreshToken: "refresh", ExpiresAt: time.Now().Add(-time.Minute),
	}))
	client, err := m.HTTPClient(fixtureAccount, nil)
	require.NoError(t, err)
	source := client.Transport.(*Transport).Source
	flow := startFixture(t, m, t.Context())
	result := make(chan error, 1)
	go func() { _, err := source.Credential(t.Context()); result <- err }()
	<-started
	err = m.SignOut(fixtureAccount)
	close(release)
	require.NoError(t, err)
	require.Error(t, <-result)
	_, found, err := store.LoadCredential(fixtureAccount)
	require.NoError(t, err)
	require.False(t, found)
	_, err = source.Credential(t.Context())
	require.Error(t, err)
	status, err := m.LoginStatus(flow.ID)
	require.NoError(t, err)
	require.Equal(t, "error", status.State)
}
