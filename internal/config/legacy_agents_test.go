package config

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMemoryConfigJSONIsStrict(t *testing.T) {
	t.Parallel()
	var m MemoryConfig
	require.NoError(t, json.Unmarshal([]byte(`{"enabled":true,"specialists":{}}`), &m))
	require.True(t, m.Enabled)
	require.Error(t, json.Unmarshal([]byte(`{"zeroMem":{"apiKey":"k"}}`), &m))
	require.Error(t, json.Unmarshal([]byte(`{"unknown":1}`), &m))
}
