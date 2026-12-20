package desktop

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDisabledComputerUse(t *testing.T) {
	b := NewComputerUse(nil)
	require.False(t, b.Status("chat").Enabled)
	require.Error(t, b.StartDesktop("chat", "Safari: open example.com", "", true))
	require.Error(t, b.Decide("chat", "id", true))
	b.Stop()
}
