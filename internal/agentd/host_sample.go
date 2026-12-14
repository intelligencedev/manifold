package agentd

import (
	"context"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	"manifold/internal/profile"
)

// hostSample describes this app process at read time. Never add it to an
// interval, infer a trend from it, or include a path or process identifier.
type hostSample struct {
	SampledAt          time.Time `json:"sampledAt"`
	HeapBytes          uint64    `json:"heapBytes"`
	Goroutines         uint64    `json:"goroutines"`
	LastGCPauseSeconds *float64  `json:"lastGCPauseSeconds"`
	ResidentBytes      *uint64   `json:"residentBytes"`
	ProfileFreeBytes   *uint64   `json:"profileFreeBytes"`
}

func sampleHost(ctx context.Context, dir string) *hostSample {
	if ctx.Err() != nil {
		return nil
	}
	samples := []metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/sched/goroutines:goroutines"},
	}
	metrics.Read(samples)
	sample := &hostSample{
		SampledAt:  time.Now().UTC(),
		HeapBytes:  samples[0].Value.Uint64(),
		Goroutines: samples[1].Value.Uint64(),
	}
	var gc debug.GCStats
	debug.ReadGCStats(&gc)
	if len(gc.Pause) > 0 {
		seconds := gc.Pause[0].Seconds()
		sample.LastGCPauseSeconds = &seconds
	}
	// Read only this process. A zero RSS can mean the platform query
	// failed even when the underlying call returned no error.
	self := process.Process{Pid: int32(os.Getpid())}
	if info, err := self.MemoryInfoWithContext(ctx); err == nil && info != nil && info.RSS > 0 {
		sample.ResidentBytes = &info.RSS
	}
	if dir != "" && ctx.Err() == nil {
		if free, err := profile.AvailableBytes(dir); err == nil {
			sample.ProfileFreeBytes = &free
		}
	}
	return sample
}
