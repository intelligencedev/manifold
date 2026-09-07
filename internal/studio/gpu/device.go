// Package gpu owns Studio's host-side GPU compute device.
//
// Studio uses GPU compute for work whose result is persisted once — offline
// analysis (STFT, mel, chroma, tempo, key, loudness), waveform peaks, impulse
// response precomputation and offline time-stretch — and never for realtime
// audio or for anything a golden render compares bit-exactly. GPU float math is
// not reproducible across vendors and drivers, so re-deriving a value on the GPU
// every render would break determinism. See wiki/architecture/compute-placement.md.
//
// Two rules are enforced here rather than left to callers:
//
//  1. A missing or unusable GPU is not an error. NewProvider always returns a
//     usable Provider; callers check Info().Available and run their CPU sibling
//     when it is false. A headless CI machine must not fail Studio startup.
//
//  2. Software (CPU-emulated) adapters are rejected by default, mirroring born's
//     preferredBackend(). An emulated GPU is slower than the tuned CPU path, so
//     falling back beats "succeeding" on a rasterizer.
//
// One device is created per process and shared. Studio consumers accept a
// Provider rather than constructing their own backend, so adding a second or
// third GPU consumer does not multiply driver contexts and VRAM.
package gpu

import (
	"fmt"
	"strings"
	"sync"

	"github.com/gogpu/gputypes"
)

// Provider hands out the process-wide GPU device. Device and Queue return nil
// when no usable GPU is present, which callers treat as "use the CPU sibling".
//
// The accessors return any rather than *wgpu.Device so that packages which only
// need to know whether a GPU exists — and the tests for them — do not link the
// GPU stack. Kernel packages type-assert to the concrete type.
type Provider interface {
	// Device returns *wgpu.Device, or nil when unavailable.
	Device() any
	// Queue returns *wgpu.Queue, or nil when unavailable.
	Queue() any
	// Info describes the selected adapter, or why there is none.
	Info() Info
}

// Info describes the resolved GPU state. It is surfaced by
// GET /api/studio/status so support can read the active backend without a
// debugger, and so the UI can explain why a GPU path is not being used.
type Info struct {
	// Available reports whether Device returns a usable device.
	Available bool `json:"available"`
	// Backend is the graphics API in use: "metal", "vulkan", "dx12", "gl".
	Backend string `json:"backend,omitempty"`
	// Adapter is the human-readable adapter name.
	Adapter string `json:"adapter,omitempty"`
	// Software reports whether the adapter is CPU-emulated. It is set even when
	// the adapter was rejected, so the reason is legible.
	Software bool `json:"software"`
	// Reason explains an unavailable GPU. Empty when Available is true.
	Reason string `json:"reason,omitempty"`
}

// Options configures provider construction.
type Options struct {
	// Disabled skips GPU probing entirely (studio.gpu.enabled = false).
	Disabled bool
	// AllowSoftwareAdapter accepts a CPU-emulated adapter instead of rejecting
	// it. Off by default; useful for support triage.
	AllowSoftwareAdapter bool

	// probe is injected by tests so they need no GPU. Nil uses the real
	// born/gogpu backend.
	probe func() (backend, error)
}

// backend is the slice of born's WebGPU backend that this package needs. Keeping
// it an interface is what lets the tests above run on a machine with no GPU.
type backend interface {
	Device() any
	Queue() any
	AdapterInfo() *gputypes.AdapterInfo
	Release()
}

type provider struct {
	device any
	queue  any
	info   Info
}

func (p *provider) Device() any { return p.device }
func (p *provider) Queue() any  { return p.queue }
func (p *provider) Info() Info  { return p.info }

// Unavailable returns a Provider that reports no GPU. It is the value to use in
// tests, in CPU-only builds, and whenever a caller needs a non-nil Provider.
func Unavailable(reason string) Provider {
	return &provider{info: Info{Available: false, Reason: reason}}
}

// NewProvider resolves the process GPU device. The returned release function is
// safe to call more than once and must be called when the owner shuts down.
//
// The error return is reserved for genuine misconfiguration. Absence of a GPU,
// probe failure and a rejected software adapter all yield a usable Provider with
// Available false, because callers have a CPU path for all three.
func NewProvider(opts Options) (Provider, func(), error) {
	if opts.Disabled {
		return Unavailable("gpu disabled by studio.gpu.enabled"), func() {}, nil
	}

	probe := opts.probe
	if probe == nil {
		probe = defaultProbe
	}

	be, err := probe()
	if err != nil {
		return Unavailable(fmt.Sprintf("gpu unavailable: %v", err)), func() {}, nil
	}
	if be == nil {
		return Unavailable("gpu unavailable: probe returned no backend"), func() {}, nil
	}

	release := releaseOnce(be)

	adapter := be.AdapterInfo()
	if adapter == nil {
		release()
		return Unavailable("gpu unavailable: adapter reported no information"), func() {}, nil
	}

	software := adapter.DeviceType == gputypes.DeviceTypeCPU
	if software && !opts.AllowSoftwareAdapter {
		// Reject rather than accept: a software rasterizer is slower than the
		// CPU sibling, so using it would be a performance regression disguised
		// as GPU acceleration.
		release()
		return &provider{info: Info{
			Available: false,
			Software:  true,
			Adapter:   adapter.Name,
			Backend:   backendName(adapter.Backend),
			Reason: fmt.Sprintf("rejected software adapter %q; set studio.gpu.allowSoftwareAdapter to use it anyway",
				adapter.Name),
		}}, func() {}, nil
	}

	device := be.Device()
	if device == nil {
		release()
		return Unavailable("gpu unavailable: backend produced no device"), func() {}, nil
	}

	return &provider{
		device: device,
		queue:  be.Queue(),
		info: Info{
			Available: true,
			Software:  software,
			Adapter:   adapter.Name,
			Backend:   backendName(adapter.Backend),
		},
	}, release, nil
}

// releaseOnce makes the release function idempotent: the composition root
// commonly defers it and also releases explicitly on shutdown, and a double free
// of a GPU device is a crash rather than a no-op.
func releaseOnce(be backend) func() {
	var once sync.Once
	return func() {
		once.Do(be.Release)
	}
}

func backendName(b gputypes.Backend) string {
	name := strings.ToLower(b.String())
	if name == "empty" || name == "unknown" {
		return ""
	}
	return name
}
