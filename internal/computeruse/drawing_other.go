//go:build !darwin || !cgo

package computeruse

import (
	"context"
	"errors"
)

// DrawScreenPath is only supported on macOS with cgo.
func DrawScreenPath(context.Context, []Point, int) error {
	return errors.New("computeruse: draw_path is only supported on macOS")
}
