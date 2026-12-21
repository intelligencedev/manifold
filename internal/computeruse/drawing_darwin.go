//go:build darwin && cgo

package computeruse

/*
#include <ApplicationServices/ApplicationServices.h>
static void postMouseEvent(CGEventType type, double x, double y) {
    CGPoint pt = CGPointMake(x, y);
    CGEventRef ev = CGEventCreateMouseEvent(NULL, type, pt, kCGMouseButtonLeft);
    if (ev != NULL) {
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}
*/
import "C"
import (
	"context"
	"errors"
	"math"
	"time"
)

// DrawScreenPath executes a smooth continuous freehand left-mouse stroke along
// global screen points using CoreGraphics CGEvents. It always releases the
// mouse button on exit or cancellation.
func DrawScreenPath(ctx context.Context, pts []Point, durationMs int) error {
	if len(pts) < 2 {
		return errors.New("computeruse: draw_path requires at least 2 points")
	}
	if len(pts) > 128 {
		return errors.New("computeruse: draw_path supports at most 128 points")
	}
	if durationMs <= 0 {
		durationMs = 450
	}
	if durationMs > 5000 {
		durationMs = 5000
	}

	// Build interpolated points so curves/lines render smoothly on Metal/PencilKit canvases.
	interp := make([]Point, 0, len(pts)*4)
	interp = append(interp, pts[0])
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		dist := math.Hypot(b.X-a.X, b.Y-a.Y)
		steps := max(2, min(24, int(math.Ceil(dist/8.0))))
		for s := 1; s <= steps; s++ {
			t := float64(s) / float64(steps)
			interp = append(interp, Point{
				X: a.X + (b.X-a.X)*t,
				Y: a.Y + (b.Y-a.Y)*t,
			})
		}
	}

	stepDelay := time.Duration(durationMs) * time.Millisecond / time.Duration(max(1, len(interp)-1))
	if stepDelay < 2*time.Millisecond {
		stepDelay = 2 * time.Millisecond
	}

	last := interp[0]
	C.postMouseEvent(C.kCGEventLeftMouseDown, C.double(last.X), C.double(last.Y))
	defer func() {
		C.postMouseEvent(C.kCGEventLeftMouseUp, C.double(last.X), C.double(last.Y))
	}()

	for i := 1; i < len(interp); i++ {
		if err := sleepCtx(ctx, stepDelay); err != nil {
			return err
		}
		last = interp[i]
		C.postMouseEvent(C.kCGEventLeftMouseDragged, C.double(last.X), C.double(last.Y))
	}
	return nil
}
