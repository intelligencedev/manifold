package desktop

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDisableNativeTextCorrections(t *testing.T) {
	DisableNativeTextCorrections()
	require.True(t, nativeTextCorrectionsDisabled())
}
