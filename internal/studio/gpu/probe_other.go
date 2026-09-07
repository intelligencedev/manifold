//go:build !darwin && !linux && !windows

package gpu

import "errors"

// defaultProbe reports no GPU on platforms the gogpu stack does not target.
// Studio runs its CPU siblings there; nothing else changes.
func defaultProbe() (backend, error) {
	return nil, errors.New("no webgpu backend for this platform")
}
