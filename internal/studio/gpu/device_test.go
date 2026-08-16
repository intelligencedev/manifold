package gpu

import (
	"errors"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/stretchr/testify/require"
)

func TestUnavailable(t *testing.T) {
	t.Parallel()

	provider := Unavailable("no adapter on this host")

	require.NotNil(t, provider, "Unavailable must return a usable provider, never nil")
	require.Nil(t, provider.Device())
	require.Nil(t, provider.Queue())

	info := provider.Info()
	require.False(t, info.Available)
	require.Equal(t, "no adapter on this host", info.Reason)
	require.False(t, info.Software)
}

// TestNewProviderRejectsSoftwareAdapter is the core contract: a CPU-emulated
// adapter is slower than the tuned CPU path, so Studio must decline it and fall
// back rather than "succeed" on a rasterizer. Crucially this is NOT an error —
// callers must not have to distinguish "no GPU" from "broken GPU".
func TestNewProviderRejectsSoftwareAdapter(t *testing.T) {
	t.Parallel()

	probe := func() (backend, error) {
		return fakeBackend{info: &gputypes.AdapterInfo{
			Name:       "SwiftShader",
			DeviceType: gputypes.DeviceTypeCPU,
			Backend:    gputypes.BackendVulkan,
		}}, nil
	}

	provider, release, err := NewProvider(Options{probe: probe})
	require.NoError(t, err)
	require.NotNil(t, release)
	defer release()

	info := provider.Info()
	require.False(t, info.Available)
	require.True(t, info.Software)
	require.Contains(t, info.Reason, "software")
	require.Nil(t, provider.Device(), "a rejected adapter must not leak a device")
}

func TestNewProviderAcceptsSoftwareAdapterWhenAllowed(t *testing.T) {
	t.Parallel()

	probe := func() (backend, error) {
		return fakeBackend{
			device: "device",
			queue:  "queue",
			info: &gputypes.AdapterInfo{
				Name:       "SwiftShader",
				DeviceType: gputypes.DeviceTypeCPU,
				Backend:    gputypes.BackendVulkan,
			},
		}, nil
	}

	provider, release, err := NewProvider(Options{AllowSoftwareAdapter: true, probe: probe})
	require.NoError(t, err)
	defer release()

	info := provider.Info()
	require.True(t, info.Available)
	require.True(t, info.Software)
	require.Equal(t, "SwiftShader", info.Adapter)
	require.NotNil(t, provider.Device())
}

func TestNewProviderAcceptsDiscreteGPU(t *testing.T) {
	t.Parallel()

	probe := func() (backend, error) {
		return fakeBackend{
			device: "device",
			queue:  "queue",
			info: &gputypes.AdapterInfo{
				Name:       "Apple M3 Max",
				DeviceType: gputypes.DeviceTypeIntegratedGPU,
				Backend:    gputypes.BackendMetal,
			},
		}, nil
	}

	provider, release, err := NewProvider(Options{probe: probe})
	require.NoError(t, err)
	defer release()

	info := provider.Info()
	require.True(t, info.Available)
	require.False(t, info.Software)
	require.Equal(t, "Apple M3 Max", info.Adapter)
	require.Equal(t, "metal", info.Backend)
	require.NotNil(t, provider.Device())
	require.NotNil(t, provider.Queue())
}

// TestNewProviderProbeFailureIsNotAnError keeps "no GPU on this machine" out of
// the error path: a headless CI box must not fail Studio startup.
func TestNewProviderProbeFailureIsNotAnError(t *testing.T) {
	t.Parallel()

	probe := func() (backend, error) {
		return nil, errors.New("no compatible adapter")
	}

	provider, release, err := NewProvider(Options{probe: probe})
	require.NoError(t, err)
	require.NotNil(t, release)
	defer release()

	info := provider.Info()
	require.False(t, info.Available)
	require.Contains(t, info.Reason, "no compatible adapter")
	require.Nil(t, provider.Device())
}

func TestNewProviderDisabled(t *testing.T) {
	t.Parallel()

	called := false
	probe := func() (backend, error) {
		called = true
		return fakeBackend{device: "device"}, nil
	}

	provider, release, err := NewProvider(Options{Disabled: true, probe: probe})
	require.NoError(t, err)
	defer release()

	require.False(t, called, "a disabled provider must not touch the GPU at all")
	require.False(t, provider.Info().Available)
	require.Contains(t, provider.Info().Reason, "disabled")
}

// TestReleaseIsIdempotent guards the composition root calling release twice
// (defer plus explicit shutdown), which must not double-free the device.
func TestReleaseIsIdempotent(t *testing.T) {
	t.Parallel()

	released := 0
	probe := func() (backend, error) {
		return fakeBackend{
			device:  "device",
			info:    &gputypes.AdapterInfo{Name: "GPU", DeviceType: gputypes.DeviceTypeDiscreteGPU},
			release: func() { released++ },
		}, nil
	}

	provider, release, err := NewProvider(Options{probe: probe})
	require.NoError(t, err)
	require.True(t, provider.Info().Available)

	release()
	release()
	require.Equal(t, 1, released)
}

type fakeBackend struct {
	device  any
	queue   any
	info    *gputypes.AdapterInfo
	release func()
}

func (f fakeBackend) Device() any                        { return f.device }
func (f fakeBackend) Queue() any                         { return f.queue }
func (f fakeBackend) AdapterInfo() *gputypes.AdapterInfo { return f.info }
func (f fakeBackend) Release() {
	if f.release != nil {
		f.release()
	}
}
