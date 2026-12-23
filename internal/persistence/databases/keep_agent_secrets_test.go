package databases

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/observability"
	"manifold/internal/persistence"
)

func TestKeepAgentSecrets(t *testing.T) {
	t.Parallel()
	existing := persistence.Agent{Provider: "openai", BaseURL: "https://a.test/v1", APIKey: "key", ExtraHeaders: map[string]string{"X-Token": "token"}}
	masked := persistence.Agent{Provider: "openai", BaseURL: "https://a.test/v1/", APIKey: observability.RedactedValue, ExtraHeaders: map[string]string{"X-Token": observability.RedactedValue}}

	kept := KeepAgentSecrets(existing, masked)
	require.Equal(t, "key", kept.APIKey)
	require.Equal(t, "token", kept.ExtraHeaders["X-Token"])

	masked.BaseURL = "https://b.test/v1"
	moved := KeepAgentSecrets(existing, masked)
	require.Empty(t, moved.APIKey)
	require.NotContains(t, moved.ExtraHeaders, "X-Token")
}
