package credentials

import (
	"strings"
	"time"
)

// Kind identifies how a stored provider credential authenticates requests.
type Kind string

const (
	KindAPIKey Kind = "api_key"
	KindOAuth  Kind = "oauth"
	// KindProviderOptions stores private vendor configuration, never an API key.
	KindProviderOptions Kind = "provider_options"
	// KindDetachedAPIKey retains a previous endpoint's encrypted key for
	// recovery. It must never be selected for authentication.
	KindDetachedAPIKey Kind = "detached_api_key"
)

// Credential is the decrypted, versioned payload stored for a provider.
// Exactly one set of fields is meaningful for each Kind.
type Credential struct {
	Kind Kind `json:"kind"`

	APIKey  string `json:"api_key,omitempty"`
	Options string `json:"options,omitempty"`

	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	IDToken      string    `json:"id_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	Scope        string    `json:"scope,omitempty"`

	// Identity is captured during login and retained across token refreshes.
	AccountID string `json:"account_id,omitempty"`
	Email     string `json:"email,omitempty"`
	OrgID     string `json:"org_id,omitempty"`
	OrgName   string `json:"org_name,omitempty"`
}

// APIKeyCredential constructs an API-key credential.
func APIKeyCredential(key string) Credential {
	return Credential{Kind: KindAPIKey, APIKey: strings.TrimSpace(key)}
}

// Valid reports whether the credential contains the secret required by its kind.
func (c Credential) Valid() bool {
	switch c.Kind {
	case KindAPIKey, KindDetachedAPIKey:
		return strings.TrimSpace(c.APIKey) != ""
	case KindProviderOptions:
		return c.Options != ""
	case KindOAuth:
		return strings.TrimSpace(c.AccessToken) != ""
	default:
		return false
	}
}

// Expired reports whether an OAuth credential is at or past its expiry.
// API-key credentials never expire; a zero OAuth expiry forces a refresh.
func (c Credential) Expired(now time.Time) bool {
	if c.Kind != KindOAuth {
		return false
	}
	return c.ExpiresAt.IsZero() || !now.Before(c.ExpiresAt)
}
