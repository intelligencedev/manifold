package computeruse

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScreenshotToScreenAndPathMapping(t *testing.T) {
	t.Parallel()
	snap := WindowSnapshot{
		Bounds:           Rect{X: 100, Y: 50, W: 800, H: 600},
		ScreenshotWidth:  400,
		ScreenshotHeight: 300,
	}
	pt, ok := ScreenshotToScreen(Point{X: 50, Y: 75}, snap)
	require.True(t, ok)
	require.Equal(t, Point{X: 200, Y: 200}, pt)

	path, ok := ScreenshotPathToScreen([]Point{{X: 0, Y: 0}, {X: 400, Y: 300}}, snap)
	require.True(t, ok)
	require.Equal(t, []Point{{X: 100, Y: 50}, {X: 900, Y: 650}}, path)

	_, ok = ScreenshotPathToScreen([]Point{{X: 10, Y: 10}}, snap)
	require.False(t, ok)

	_, ok = ScreenshotToScreen(Point{X: 10, Y: 10}, WindowSnapshot{})
	require.False(t, ok)
}
