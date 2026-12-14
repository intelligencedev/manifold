package providerauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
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
	generation   uint64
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
	generation := t.generation
	t.mu.RUnlock()
	return t.credential(ctx, generation)
}

func (t *TokenSource) credential(ctx context.Context, generation uint64) (credentials.Credential, error) {
	if err := ctx.Err(); err != nil {
		return credentials.Credential{}, err
	}
	t.mu.RLock()
	if generation != t.generation {
		t.mu.RUnlock()
		return credentials.Credential{}, &ErrReauthRequired{Provider: t.descriptor.Provider}
	}
	if t.loaded && !t.cached.Expired(t.now()) {
		credential := t.cached
		t.mu.RUnlock()
		return credential, nil
	}
	t.mu.RUnlock()

	value, err, _ := t.group.Do(strconv.FormatUint(generation, 10), func() (any, error) {
		cred, found, loadErr := t.store.LoadCredential(t.descriptor.Provider)
		if loadErr != nil {
			return credentials.Credential{}, loadErr
		}
		if !found || cred.Kind != credentials.KindOAuth {
			return credentials.Credential{}, &ErrReauthRequired{Provider: t.descriptor.Provider}
		}
		t.mu.RLock()
		if generation != t.generation {
			t.mu.RUnlock()
			return credentials.Credential{}, &ErrReauthRequired{Provider: t.descriptor.Provider}
		}
		forceRefresh := t.forceRefresh
		t.mu.RUnlock()
		if !forceRefresh && !cred.Expired(t.now()) {
			return t.commit(ctx, generation, cred, false)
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
		return t.commit(ctx, generation, refreshed, true)
	})
	if err != nil {
		return credentials.Credential{}, err
	}
	return value.(credentials.Credential), nil
}

func (t *TokenSource) commit(ctx context.Context, generation uint64, cred credentials.Credential, save bool) (credentials.Credential, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return credentials.Credential{}, err
	}
	if generation != t.generation {
		return credentials.Credential{}, &ErrReauthRequired{Provider: t.descriptor.Provider}
	}
	if save {
		if err := t.store.SaveCredential(t.descriptor.Provider, cred); err != nil {
			return credentials.Credential{}, err
		}
	}
	t.cached = cred
	t.loaded = true
	t.forceRefresh = false
	return cred, nil
}

// A new account must not share the old account's refresh result or cache.
func (t *TokenSource) changeAccount(write func() error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := write(); err != nil {
		return err
	}
	t.generation++
	t.loaded = false
	t.forceRefresh = false
	t.cached = credentials.Credential{}
	return nil
}

// Only a 401 for the credential still in use can initiate a retry. An
// older request must never be replayed under a replacement account.
func (t *TokenSource) retry(ctx context.Context, rejected credentials.Credential) (credentials.Credential, error) {
	t.mu.Lock()
	if !t.loaded || t.cached.AccessToken != rejected.AccessToken {
		t.mu.Unlock()
		return credentials.Credential{}, &ErrReauthRequired{Provider: t.descriptor.Provider}
	}
	generation := t.generation
	t.loaded = false
	t.forceRefresh = true
	t.cached = credentials.Credential{}
	t.mu.Unlock()
	return t.credential(ctx, generation)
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
