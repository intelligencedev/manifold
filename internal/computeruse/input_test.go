package computeruse

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInputCountsSinceNamesOnlyKinds(t *testing.T) {
	t.Parallel()
	was := InputCounts{Key: 4, Click: 3, Drag: 2, Scroll: 1}
	require.Empty(t, was.Since(was))
	require.Equal(t, "key", InputCounts{Key: 5, Click: 3, Drag: 2, Scroll: 1}.Since(was))
	require.Equal(t, "click+scroll", InputCounts{Key: 4, Click: 9, Drag: 2, Scroll: 7}.Since(was))
	require.Equal(t, "drag", InputCounts{Key: 4, Click: 3, Drag: 3, Scroll: 1}.Since(was))
}
