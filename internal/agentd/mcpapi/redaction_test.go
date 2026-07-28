package mcpapi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRedactSecretMap(t *testing.T) {
	safe, secretKeys := RedactSecretMap(map[string]string{
		"BRAVE_API_KEY":       "super-secret",
		"BRAVE_MCP_TRANSPORT": "stdio",
	})
	require.Equal(t, map[string]string{"BRAVE_MCP_TRANSPORT": "stdio"}, safe)
	require.Equal(t, []string{"BRAVE_API_KEY"}, secretKeys)
}

func TestRedactSecretMapNil(t *testing.T) {
	safe, secretKeys := RedactSecretMap(nil)
	require.Nil(t, safe)
	require.Empty(t, secretKeys)
}

func TestRedactSecretMapSortsSecretKeys(t *testing.T) {
	_, secretKeys := RedactSecretMap(map[string]string{
		"ZED_TOKEN":     "a",
		"ALPHA_API_KEY": "b",
		"PLAIN":         "c",
	})
	require.Equal(t, []string{"ALPHA_API_KEY", "ZED_TOKEN"}, secretKeys)
}

func TestMergeSecretMapPreservesOmitted(t *testing.T) {
	stored := map[string]string{"BRAVE_API_KEY": "kept", "MODE": "stdio"}
	incoming := map[string]string{"MODE": "http"} // secret omitted by the redacted client
	require.Equal(t, map[string]string{"BRAVE_API_KEY": "kept", "MODE": "http"},
		MergeSecretMap(stored, incoming))
}

func TestMergeSecretMapOverwritesProvided(t *testing.T) {
	stored := map[string]string{"BRAVE_API_KEY": "old"}
	incoming := map[string]string{"BRAVE_API_KEY": "new"}
	require.Equal(t, map[string]string{"BRAVE_API_KEY": "new"},
		MergeSecretMap(stored, incoming))
}

func TestMergeSecretMapDeletesOnEmptyValue(t *testing.T) {
	stored := map[string]string{"BRAVE_API_KEY": "old", "MODE": "stdio"}
	incoming := map[string]string{"BRAVE_API_KEY": "", "MODE": "stdio"}
	require.Equal(t, map[string]string{"MODE": "stdio"},
		MergeSecretMap(stored, incoming))
}

func TestMergeSecretMapEmptyResultIsNil(t *testing.T) {
	require.Nil(t, MergeSecretMap(nil, nil))
}
