package computeruse

// ScreenshotToScreen maps a window-local screenshot pixel coordinate into
// global macOS top-left screen points using the snapshot's window bounds and
// resized PNG dimensions.
func ScreenshotToScreen(pt Point, snap WindowSnapshot) (Point, bool) {
	if snap.Bounds.W <= 0 || snap.Bounds.H <= 0 || snap.ScreenshotWidth <= 0 || snap.ScreenshotHeight <= 0 {
		return Point{}, false
	}
	sx := snap.Bounds.W / float64(snap.ScreenshotWidth)
	sy := snap.Bounds.H / float64(snap.ScreenshotHeight)
	return Point{
		X: snap.Bounds.X + pt.X*sx,
		Y: snap.Bounds.Y + pt.Y*sy,
	}, true
}

// ScreenshotPathToScreen maps a slice of window-local screenshot pixel points
// into global macOS top-left screen points.
func ScreenshotPathToScreen(pts []Point, snap WindowSnapshot) ([]Point, bool) {
	if len(pts) < 2 {
		return nil, false
	}
	out := make([]Point, 0, len(pts))
	for _, pt := range pts {
		mapped, ok := ScreenshotToScreen(pt, snap)
		if !ok {
			return nil, false
		}
		out = append(out, mapped)
	}
	return out, true
}
