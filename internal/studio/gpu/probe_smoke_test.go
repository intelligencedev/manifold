package gpu

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRealProviderSmoke exercises the actual GPU on the machine running the
// tests. It is skipped under -short (which CI uses) because CI runners have no
// usable adapter, and it asserts only invariants that must hold on every
// machine: the call never errors, always yields a usable Provider, and reports a
// consistent Info.
//
// Run it directly to record a host-matrix entry:
//
//	go test ./internal/studio/gpu/ -run TestRealProviderSmoke -v
func TestRealProviderSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("requires a real GPU adapter")
	}

	provider, release, err := NewProvider(Options{})
	require.NoError(t, err, "absence of a GPU must never surface as an error")
	require.NotNil(t, provider)
	require.NotNil(t, release)
	defer release()

	info := provider.Info()
	t.Logf("gpu available=%v backend=%q adapter=%q software=%v reason=%q",
		info.Available, info.Backend, info.Adapter, info.Software, info.Reason)

	if !info.Available {
		require.NotEmpty(t, info.Reason, "an unavailable GPU must explain itself")
		require.Nil(t, provider.Device())
		return
	}

	require.NotNil(t, provider.Device())
	require.NotNil(t, provider.Queue())
	require.NotEmpty(t, info.Adapter)
	require.Empty(t, info.Reason, "an available GPU has nothing to explain")
	require.False(t, info.Software, "default options must never accept a software adapter")
}
