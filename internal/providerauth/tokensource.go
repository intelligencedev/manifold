package providerauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"manifold/internal/credentials"
)

// Store is the credential-store subset required by OAuth token management.
type Store interface {
	LoadCredential(provider string) (credentials.Credential, bool, error)
	SaveCredential(provider string, cred credentials.Credential) error
}

// ErrReauthRequired means an expired token cannot be refreshed.
type ErrReauthRequired struct{ Provider string }

func (e *ErrReauthRequired) Error() string {
	return fmt.Sprintf("provider %q requires signing in again", e.Provider)
}

// TokenSource obtains one provider's current credential and single-flights refreshes.
type TokenSource struct {
	descriptor   Descriptor
	store        Store
	httpClient   *http.Client
	now          func() time.Time
	group        singleflight.Group
	mu           sync.RWMutex
	cached       credentials.Credential
	loaded       bool
	forceRefresh bool
}

func NewTokenSource(descriptor Descriptor, store Store, httpClient *http.Client) *TokenSource {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &TokenSource{descriptor: descriptor, store: store, httpClient: httpClient, now: time.Now}
}

// Credential returns a non-expired OAuth credential, refreshing and persisting it when needed.
func (t *TokenSource) Credential(ctx context.Context) (credentials.Credential, error) {
	t.mu.RLock()
	if t.loaded && !t.cached.Expired(t.now()) {
		credential := t.cached
		t.mu.RUnlock()
		return credential, nil
	}
	t.mu.RUnlock()

	value, err, _ := t.group.Do(t.descriptor.Provider, func() (any, error) {
		cred, found, loadErr := t.store.LoadCredential(t.descriptor.Provider)
		if loadErr != nil {
			return credentials.Credential{}, loadErr
		}
		if !found || cred.Kind != credentials.KindOAuth {
			return credentials.Credential{}, &ErrReauthRequired{Provider: t.descriptor.Provider}
		}
		t.mu.RLock()
		forceRefresh := t.forceRefresh
		t.mu.RUnlock()
		if !forceRefresh && !cred.Expired(t.now()) {
			t.setCached(cred)
			return cred, nil
		}
		if cred.RefreshToken == "" {
			return credentials.Credential{}, &ErrReauthRequired{Provider: t.descriptor.Provider}
		}
		if t.descriptor.Refresh == nil {
			return credentials.Credential{}, errors.New("provider OAuth refresh is not configured")
		}
		refreshed, refreshErr := t.descriptor.Refresh(ctx, t.httpClient, cred)
		if refreshErr != nil {
			return credentials.Credential{}, refreshErr
		}
		preserveIdentity(&refreshed, cred)
		if err := t.store.SaveCredential(t.descriptor.Provider, refreshed); err != nil {
			return credentials.Credential{}, err
		}
		t.setCached(refreshed)
		return refreshed, nil
	})
	if err != nil {
		return credentials.Credential{}, err
	}
	return value.(credentials.Credential), nil
}

func (t *TokenSource) setCached(cred credentials.Credential) {
	t.mu.Lock()
	t.cached = cred
	t.loaded = true
	t.forceRefresh = false
	t.mu.Unlock()
}

// Invalidate makes the next Credential call re-read and, if needed, refresh.
func (t *TokenSource) Invalidate() {
	t.mu.Lock()
	t.loaded = false
	t.forceRefresh = true
	t.cached = credentials.Credential{}
	t.mu.Unlock()
}

func preserveIdentity(next *credentials.Credential, previous credentials.Credential) {
	if next.AccountID == "" {
		next.AccountID = previous.AccountID
	}
	if next.Email == "" {
		next.Email = previous.Email
	}
	if next.OrgID == "" {
		next.OrgID = previous.OrgID
	}
	if next.OrgName == "" {
		next.OrgName = previous.OrgName
	}
}
