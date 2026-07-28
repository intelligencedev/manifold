package providerauth

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/credentials"
)

type memoryStore struct {
	mu    sync.Mutex
	creds map[string]credentials.Credential
}

func (s *memoryStore) LoadCredential(provider string) (credentials.Credential, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	credential, ok := s.creds[provider]
	return credential, ok, nil
}

func (s *memoryStore) SaveCredential(provider string, credential credentials.Credential) error {
	s.mu.Lock()
	s.creds[provider] = credential
	s.mu.Unlock()
	return nil
}

func TestPKCEAndState(t *testing.T) {
	pair, err := NewPKCE()
	require.NoError(t, err)
	require.Len(t, pair.Verifier, 86)
	require.Len(t, pair.Challenge, 43)
	state, err := NewState()
	require.NoError(t, err)
	require.Len(t, state, 43)
}

func TestTokenSourceRefreshesOnceForConcurrentCallers(t *testing.T) {
	store := &memoryStore{creds: map[string]credentials.Credential{
		"test-account": {Kind: credentials.KindOAuth, AccessToken: "old", RefreshToken: "refresh", ExpiresAt: time.Now().Add(-time.Second), AccountID: "account"},
	}}
	var refreshes atomic.Int32
	descriptor := Descriptor{Provider: "test-account", Refresh: func(context.Context, *http.Client, credentials.Credential) (credentials.Credential, error) {
		refreshes.Add(1)
		return credentials.Credential{Kind: credentials.KindOAuth, AccessToken: "new", RefreshToken: "new-refresh", ExpiresAt: time.Now().Add(time.Hour)}, nil
	}}
	source := NewTokenSource(descriptor, store, nil)
	var group sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		group.Add(1)
		go func() {
			defer group.Done()
			credential, err := source.Credential(context.Background())
			if err != nil {
				errs <- err
				return
			}
			if credential.AccessToken != "new" {
				errs <- fmt.Errorf("access token = %q, want new", credential.AccessToken)
			}
		}()
	}
	group.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, int32(1), refreshes.Load())
	credential, found, err := store.LoadCredential("test-account")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "account", credential.AccountID)
}

func TestTokenSourceRequiresReauthenticationWithoutRefreshToken(t *testing.T) {
	store := &memoryStore{creds: map[string]credentials.Credential{
		"test-account": {Kind: credentials.KindOAuth, AccessToken: "old", ExpiresAt: time.Now().Add(-time.Second)},
	}}
	source := NewTokenSource(Descriptor{Provider: "test-account"}, store, nil)
	_, err := source.Credential(context.Background())
	var target *ErrReauthRequired
	require.ErrorAs(t, err, &target)
}

func TestTransportRetriesOneUnauthorizedResponseWithoutMutatingRequest(t *testing.T) {
	store := &memoryStore{creds: map[string]credentials.Credential{
		"test-account": {Kind: credentials.KindOAuth, AccessToken: "old", RefreshToken: "refresh", ExpiresAt: time.Now().Add(time.Hour)},
	}}
	var refreshes atomic.Int32
	descriptor := Descriptor{Provider: "test-account", Refresh: func(context.Context, *http.Client, credentials.Credential) (credentials.Credential, error) {
		refreshes.Add(1)
		return credentials.Credential{Kind: credentials.KindOAuth, AccessToken: "new", RefreshToken: "refresh", ExpiresAt: time.Now().Add(time.Hour)}, nil
	}}
	var seen []string
	base := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		seen = append(seen, request.Header.Get("Authorization"))
		status := http.StatusUnauthorized
		if len(seen) == 2 {
			status = http.StatusOK
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header), Request: request}, nil
	})
	transport := &Transport{Base: base, Source: NewTokenSource(descriptor, store, nil), Decorate: func(request *http.Request, credential credentials.Credential) {
		request.Header.Set("Authorization", "Bearer "+credential.AccessToken)
	}}
	req, err := http.NewRequest(http.MethodPost, "https://example.test", bytes.NewReader([]byte("payload")))
	require.NoError(t, err)
	req.Header.Set("Authorization", "unchanged")
	response, err := transport.RoundTrip(req)
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, http.StatusOK, response.StatusCode)
	require.Equal(t, []string{"Bearer old", "Bearer new"}, seen)
	require.Equal(t, "unchanged", req.Header.Get("Authorization"))
	require.Equal(t, int32(1), refreshes.Load())
}

func TestAccountDecorators(t *testing.T) {
	request, err := http.NewRequest(http.MethodGet, "https://example.test", nil)
	require.NoError(t, err)
	request.Header.Set("x-api-key", "key")
	decorateOpenAIAccount(request, credentials.Credential{AccessToken: "token", AccountID: "account"})
	require.Equal(t, "Bearer token", request.Header.Get("Authorization"))
	require.Empty(t, request.Header.Get("x-api-key"))
	require.Equal(t, "account", request.Header.Get("chatgpt-account-id"))

	request.Header.Set("anthropic-beta", "feature-1")
	decorateAnthropicAccount(request, credentials.Credential{AccessToken: "token"})
	require.Equal(t, "feature-1,oauth-2025-04-20", request.Header.Get("anthropic-beta"))
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }
