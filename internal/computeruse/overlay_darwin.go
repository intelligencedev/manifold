//go:build darwin && cgo

package computeruse

/*
#include <stdlib.h>
extern void manifoldOverlayShowPoint(double x, double y, const char *label, int dryRun);
extern void manifoldOverlayShowPath(const double *xs, const double *ys, int count, const char *label, int dryRun);
extern void manifoldOverlayClear(void);
*/
import "C"
import "unsafe"

// ShowClickOverlay displays a click-through visual ring and optional label at
// global screen point pt.
func ShowClickOverlay(pt Point, label string, dryRun bool) {
	cLabel := C.CString(label)
	defer C.free(unsafe.Pointer(cLabel))
	dr := C.int(0)
	if dryRun {
		dr = 1
	}
	C.manifoldOverlayShowPoint(C.double(pt.X), C.double(pt.Y), cLabel, dr)
}

// ShowPathOverlay displays a click-through visual polyline preview in global
// screen coordinates.
func ShowPathOverlay(pts []Point, label string, dryRun bool) {
	if len(pts) < 2 {
		return
	}
	xs := make([]C.double, len(pts))
	ys := make([]C.double, len(pts))
	for i, p := range pts {
		xs[i] = C.double(p.X)
		ys[i] = C.double(p.Y)
	}
	cLabel := C.CString(label)
	defer C.free(unsafe.Pointer(cLabel))
	dr := C.int(0)
	if dryRun {
		dr = 1
	}
	C.manifoldOverlayShowPath(&xs[0], &ys[0], C.int(len(pts)), cLabel, dr)
}

// ClearOverlay hides any active visual overlay.
func ClearOverlay() {
	C.manifoldOverlayClear()
}
