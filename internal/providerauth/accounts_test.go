package providerauth

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"manifold/internal/credentials"

	"github.com/stretchr/testify/require"
)

func accountFixtureResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: req, Header: make(http.Header)}
}

func TestAccountExchangeAndRefresh(t *testing.T) {
	t.Parallel()
	identity := base64.RawURLEncoding.EncodeToString([]byte(`{"https://api.openai.com/auth":{"chatgpt_account_id":"fixture"},"https://api.openai.com/profile":{"email":"a@example.invalid"}}`))
	for _, tc := range []struct{ provider, payload string }{
		{openAIAccountProvider, `"id_token":"fixture.` + identity + `.fixture"`},
		{anthropicAccountProvider, `"account":{"uuid":"fixture","email_address":"a@example.invalid"},"organization":{"name":"local","uuid":"org"}`},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			d, ok := Lookup(tc.provider)
			require.True(t, ok)
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				require.Equal(t, d.TokenURL, req.URL.String())
				require.Equal(t, http.MethodPost, req.Method)
				body, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				if calls == 1 {
					require.Contains(t, string(body), "authorization_code")
					return accountFixtureResponse(req, 200, `{"access_token":"initial","refresh_token":"original","expires_in":3600,`+tc.payload+`}`), nil
				}
				require.Contains(t, string(body), "original")
				return accountFixtureResponse(req, 200, `{"access_token":"next","expires_in":3600}`), nil
			})}
			first, err := d.Exchange(t.Context(), client, "code", "verify", "http://localhost/callback", "state")
			require.NoError(t, err)
			require.Equal(t, "fixture", first.AccountID)
			require.Equal(t, "a@example.invalid", first.Email)
			require.False(t, first.Expired(time.Now()))
			req, err := http.NewRequest("POST", "https://example.invalid", nil)
			require.NoError(t, err)
			req.Header.Set("x-api-key", "unused")
			d.Decorate(req, first)
			d.Decorate(req, first)
			require.Empty(t, req.Header.Get("x-api-key"))
			require.Equal(t, "Bearer initial", req.Header.Get("Authorization"))
			if tc.provider == anthropicAccountProvider {
				require.Equal(t, anthropicOAuthBeta, req.Header.Get("anthropic-beta"))
			}
			next, err := d.Refresh(t.Context(), client, first)
			require.NoError(t, err)
			require.Equal(t, "next", next.AccessToken)
			require.Equal(t, "original", next.RefreshToken)
			require.Equal(t, 2, calls)
		})
	}
}

func TestAccountRedirectsStopAtProvider(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{anthropicAccountProvider, openAIAccountProvider} {
		d, _ := Lookup(provider)
		calls := 0
		base := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.Host == "other.invalid" {
				return accountFixtureResponse(req, 400, ""), nil
			}
			resp := accountFixtureResponse(req, 307, "")
			resp.Header.Set("Location", "https://other.invalid")
			return resp, nil
		})}
		_, err := d.Exchange(t.Context(), base, "code", "fixture", "http://localhost/callback", "state")
		require.Error(t, err)
		require.Equal(t, 1, calls)
		store := &memoryStore{creds: map[string]credentials.Credential{provider: {Kind: credentials.KindOAuth, AccessToken: "fixture", ExpiresAt: time.Now().Add(time.Hour)}}}
		client, err := NewManager(store).HTTPClient(provider, base)
		require.NoError(t, err)
		response, err := client.Get("https://example.invalid/")
		require.NoError(t, err)
		response.Body.Close()
		require.Equal(t, 307, response.StatusCode)
		require.Nil(t, base.CheckRedirect)
		require.Equal(t, 2, calls)
	}
}

func TestUnauthorizedOldRequestDoesNotRetryAfterReconnect(t *testing.T) {
	t.Parallel()
	old := credentials.Credential{Kind: credentials.KindOAuth, AccessToken: "old", RefreshToken: "fixture", ExpiresAt: time.Now().Add(time.Hour)}
	store := &memoryStore{creds: map[string]credentials.Credential{"test": old}}
	source := NewTokenSource(Descriptor{Provider: "test", Refresh: func(context.Context, *http.Client, credentials.Credential) (credentials.Credential, error) {
		t.Error("refreshed a different account")
		return credentials.Credential{}, context.Canceled
	}}, store, nil)
	base := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.NoError(t, source.changeAccount(func() error { next := old; next.AccessToken = "new"; return store.SaveCredential("test", next) }))
		return accountFixtureResponse(req, 401, ""), nil
	})
	req, err := http.NewRequestWithContext(t.Context(), "GET", "https://example.invalid", nil)
	require.NoError(t, err)
	tr := Transport{Base: base, Source: source, Decorate: decorateOpenAIAccount}
	resp, err := tr.RoundTrip(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, 401, resp.StatusCode)
}

func TestAccountExchangeRejectsInvalidResponses(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{openAIAccountProvider, anthropicAccountProvider} {
		d, _ := Lookup(provider)
		for _, body := range []string{"{", `{}`, `{"access_token":" "}`, strings.Repeat(" ", 1<<20) + `{"access_token":"unexpected"}`} {
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) { return accountFixtureResponse(req, 200, body), nil })}
			_, err := d.Exchange(t.Context(), client, "code", "verify", "http://localhost/callback", "state")
			require.Error(t, err)
			_, err = d.Refresh(t.Context(), client, credentials.Credential{RefreshToken: "fixture"})
			require.Error(t, err)
		}
	}
}

func TestAccountMissingAndCancelled(t *testing.T) {
	t.Parallel()
	store := &memoryStore{creds: map[string]credentials.Credential{}}
	m := NewManager(store)
	require.Error(t, m.SignOut("missing"))
	_, err := m.HTTPClient(openAIAccountProvider, nil)
	var missing *ErrNotSignedIn
	require.ErrorAs(t, err, &missing)
	require.ErrorContains(t, err, "not signed in")
	status, err := m.Status(openAIAccountProvider)
	require.NoError(t, err)
	require.False(t, status.SignedIn)
	_, err = m.Status("other")
	require.Error(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d, _ := Lookup(anthropicAccountProvider)
	_, err = NewTokenSource(d, store, nil).Credential(ctx)
	require.ErrorIs(t, err, context.Canceled)
}
