//go:build darwin || linux || windows

package gpu

import (
	"fmt"

	"github.com/gogpu/gputypes"
	wgpu "github.com/gogpu/wgpu"
)

// defaultProbe acquires a GPU device through gogpu/wgpu, mirroring the sequence
// born uses in its WebGPU backend.
//
// Studio creates its own device rather than borrowing born's. That is a
// deliberate, documented compromise, not an oversight: born owns an instance,
// adapter, device and queue privately and exposes neither the raw *wgpu.Device
// nor a custom-shader dispatch entry point (its Device() returns a tensor.Device
// enum). Studio's kernels are hand-written WGSL, so they need the device itself.
// Sharing one device across born and Studio — wiki/architecture/compute-placement.md
// D5 — needs an upstream born change to expose its device, ideally as a
// gpucontext.DeviceProvider. Until then this package is the single owner of
// Studio's device, so the sharing seam still holds within Studio and only the
// cross-library half is outstanding.
//
// Note that born's own New() falls back to a software backend when hardware
// initialization fails. This probe deliberately does not: NewProvider decides
// what to do about a software adapter, and its default is to reject.
// KNOWN ISSUE (macOS 15 / Apple M3 Max, gogpu/wgpu v0.30.22): this sequence is
// unreliable. CreateInstance, RequestAdapter and RequestDevice all succeed and
// the adapter correctly reports "Apple M3 Max" / Metal / DiscreteGPU, but
// Device.Queue() frequently returns nil, leaving the device unusable. Observed
// behavior is per-process rather than per-call: within one process every attempt
// agrees, while separate runs of the identical code disagree. Retrying in-process
// therefore does not help and is not attempted. born's backend hits the same API
// and does obtain a queue, so this is not a property of the hardware.
//
// The root cause is not isolated. It is safe regardless: a nil queue is reported
// as "GPU unavailable" and every Studio GPU path has a CPU sibling, so the
// failure mode is reduced speed, never wrong results. Do not "fix" this by
// accepting a device without a queue.
//
// TestRealProviderSmoke records what actually happens on a given machine and is
// the place to check after a gogpu upgrade.
func defaultProbe() (backend, error) {
	instance, err := wgpu.CreateInstance(&wgpu.InstanceDescriptor{
		Backends: wgpu.BackendsPrimary,
	})
	if err != nil {
		return nil, fmt.Errorf("create instance: %w", err)
	}

	adapter, err := instance.RequestAdapter(&wgpu.RequestAdapterOptions{
		PowerPreference: gputypes.PowerPreferenceHighPerformance,
	})
	if err != nil {
		instance.Release()
		return nil, fmt.Errorf("request adapter: %w", err)
	}

	info := adapter.Info()

	device, err := adapter.RequestDevice(nil)
	if err != nil {
		adapter.Release()
		instance.Release()
		return nil, fmt.Errorf("request device: %w", err)
	}

	queue := device.Queue()
	if queue == nil {
		device.Release()
		adapter.Release()
		instance.Release()
		return nil, fmt.Errorf("device produced no queue")
	}

	return &wgpuBackend{
		instance: instance,
		adapter:  adapter,
		device:   device,
		queue:    queue,
		info:     &info,
	}, nil
}

type wgpuBackend struct {
	instance *wgpu.Instance
	adapter  *wgpu.Adapter
	device   *wgpu.Device
	queue    *wgpu.Queue
	info     *gputypes.AdapterInfo
}

func (b *wgpuBackend) Device() any                        { return b.device }
func (b *wgpuBackend) Queue() any                         { return b.queue }
func (b *wgpuBackend) AdapterInfo() *gputypes.AdapterInfo { return b.info }

func (b *wgpuBackend) Release() {
	// Reverse acquisition order; each Release is nil-safe at this layer because
	// defaultProbe never returns a partially constructed backend.
	b.device.Release()
	b.adapter.Release()
	b.instance.Release()
}
