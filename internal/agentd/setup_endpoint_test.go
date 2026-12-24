package agentd

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

// A keyless model server elsewhere on the network is allowed only through the
// local providers, and the refusal for the others says which ones to pick.
func TestValidateSetupEndpointLANHTTP(t *testing.T) {
	t.Parallel()
	const lan = "http://192.0.2.7:8080/v1"
	for _, tc := range []struct {
		provider, endpoint, key string
		ok                      bool
	}{
		{"llamacpp", lan, "", true},
		{"local", lan, "", true},
		{"llamacpp", lan, "synthetic-key", false},
		{"llamacpp", "http://192.168.1.7:32182/v1", "synthetic-key", true},
		{"local", "http://10.0.0.5:8080/v1", "synthetic-key", true},
		{"openai", "http://192.168.1.7:32182/v1", "synthetic-key", false},
		{"openai", lan, "synthetic-key", false},
		{"openai", "http://127.0.0.1:8080/v1", "synthetic-key", true},
		{"openai", "https://192.0.2.7/v1", "synthetic-key", true},
	} {
		p, ok := config.ProviderDefaults(tc.provider)
		require.True(t, ok)
		err := validateSetupEndpoint(p, tc.endpoint, tc.key)
		if tc.ok {
			require.NoError(t, err, tc)
			continue
		}
		require.Error(t, err, tc)
		require.Contains(t, err.Error(), "choose llama.cpp or Local", tc)
	}
}
