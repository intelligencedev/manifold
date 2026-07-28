// Package providerauth implements OAuth credentials for subscription-backed LLM providers.
package providerauth

import (
	"context"
	"net/http"
	"strings"

	"manifold/internal/credentials"
)

// Descriptor contains the protocol-specific behavior for an OAuth provider.
type Descriptor struct {
	Provider        string
	ClientID        string
	AuthorizeURL    string
	TokenURL        string
	Scope           string
	CallbackPorts   []int
	CallbackPath    string
	AuthorizeParams func() map[string]string
	Exchange        func(context.Context, *http.Client, string, string, string, string) (credentials.Credential, error)
	Refresh         func(context.Context, *http.Client, credentials.Credential) (credentials.Credential, error)
	Decorate        func(*http.Request, credentials.Credential)
}

var descriptors = map[string]Descriptor{}

func registerDescriptor(descriptor Descriptor) {
	descriptors[strings.ToLower(strings.TrimSpace(descriptor.Provider))] = descriptor
}

// Lookup returns the descriptor for an OAuth-based Manifold provider.
func Lookup(provider string) (Descriptor, bool) {
	descriptor, ok := descriptors[strings.ToLower(strings.TrimSpace(provider))]
	return descriptor, ok
}

// IsOAuthProvider reports whether provider is authenticated by an OAuth credential.
func IsOAuthProvider(provider string) bool {
	_, ok := Lookup(provider)
	return ok
}
