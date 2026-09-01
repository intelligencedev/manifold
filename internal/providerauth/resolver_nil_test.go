package providerauth

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// server.go leaves *Manager nil when the process has no credential store, and
// that nil pointer is stored in an AuthResolver interface — which is then
// non-nil, so callers' `resolver == nil` guards do not fire. Before this guard
// the nil receiver dereferenced m.store and took down startup with a SIGSEGV
// the moment any specialist used an account-backed provider.
func TestManagerHTTPClient_NilReceiverReportsNoCredentialStore(t *testing.T) {
	t.Parallel()

	var manager *Manager

	client, err := manager.HTTPClient("openai-account", nil)

	require.Nil(t, client)
	require.ErrorContains(t, err, "no credential store")
}
