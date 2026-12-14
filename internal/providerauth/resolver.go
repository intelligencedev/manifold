package providerauth

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ErrNotSignedIn means no OAuth credential has been stored for a provider.
type ErrNotSignedIn struct{ Provider string }

func (e *ErrNotSignedIn) Error() string {
	return fmt.Sprintf("provider %q is not signed in", e.Provider)
}

type accountStore interface {
	Store
	DeleteCredential(provider string) error
}

// Manager owns OAuth token sources and exposes account status without secrets.
type Manager struct {
	store   accountStore
	mu      sync.Mutex
	sources map[string]*TokenSource
	flows   map[string]*loginFlow
}

func NewManager(store accountStore) *Manager {
	return &Manager{store: store, sources: map[string]*TokenSource{}, flows: map[string]*loginFlow{}}
}

func (m *Manager) HTTPClient(provider string, base *http.Client) (*http.Client, error) {
	// A nil *Manager reaches here whenever the process has no credential store:
	// server.go leaves the pointer nil and it is stored in an AuthResolver
	// interface, which is then non-nil, so callers' `resolver == nil` guards do
	// not fire. Answering with the error those guards intended beats
	// dereferencing m.store and taking down startup with a segfault.
	if m == nil {
		return nil, fmt.Errorf("llm provider %q requires a signed-in account; this process has no credential store", provider)
	}
	descriptor, ok := Lookup(provider)
	if !ok {
		return nil, fmt.Errorf("provider %q does not use OAuth", provider)
	}
	if _, found, err := m.store.LoadCredential(descriptor.Provider); err != nil {
		return nil, err
	} else if !found {
		return nil, &ErrNotSignedIn{Provider: descriptor.Provider}
	}
	if base == nil {
		base = http.DefaultClient
	}
	m.mu.Lock()
	source := m.sources[descriptor.Provider]
	if source == nil {
		source = NewTokenSource(descriptor, m.store, base)
		m.sources[descriptor.Provider] = source
	}
	m.mu.Unlock()
	copyClient := providerClient(base)
	copyClient.Transport = &Transport{Base: base.Transport, Source: source, Decorate: descriptor.Decorate}
	return copyClient, nil
}

// Status returns account metadata while never exposing credential material.
func (m *Manager) Status(provider string) (Status, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	status := Status{Provider: provider}
	if _, ok := Lookup(provider); !ok {
		return status, fmt.Errorf("provider %q does not use OAuth", provider)
	}
	cred, found, err := m.store.LoadCredential(provider)
	if err != nil {
		return status, err
	}
	if !found {
		return status, nil
	}
	return Status{Provider: provider, SignedIn: true, Email: cred.Email, AccountID: cred.AccountID, OrgName: cred.OrgName, ExpiresAt: cred.ExpiresAt}, nil
}

// SignOut stops pending callbacks and removes the account even if a refresh is in flight.
func (m *Manager) SignOut(provider string) error {
	descriptor, ok := Lookup(provider)
	if !ok {
		return fmt.Errorf("provider %q does not use OAuth", provider)
	}
	provider = descriptor.Provider
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, flow := range m.flows {
		if flow.Provider == provider {
			if flow.stateValue.State == "pending" {
				m.stopFlowLocked(flow, "error", "sign-in cancelled")
			} else {
				delete(m.flows, id)
			}
		}
	}
	return m.changeAccountLocked(provider, func() error { return m.store.DeleteCredential(provider) })
}

// Manager mutations take the manager lock before the source lock. Refresh
// only takes the source lock and never holds it over the network.
func (m *Manager) changeAccountLocked(provider string, write func() error) error {
	if source := m.sources[provider]; source != nil {
		return source.changeAccount(write)
	}
	return write()
}

type Status struct {
	Provider  string    `json:"provider"`
	SignedIn  bool      `json:"signed_in"`
	Email     string    `json:"email,omitempty"`
	AccountID string    `json:"account_id,omitempty"`
	OrgName   string    `json:"org_name,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
}
