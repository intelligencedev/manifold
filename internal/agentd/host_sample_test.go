package agentd

import (
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHostSample(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Nil(t, sampleHost(ctx, dir))

	runtime.GC()
	before := time.Now()
	sample := sampleHost(t.Context(), dir)
	require.NotNil(t, sample)
	require.WithinRange(t, sample.SampledAt, before, time.Now())
	require.Positive(t, sample.HeapBytes)
	require.Positive(t, sample.Goroutines)
	require.NotNil(t, sample.LastGCPauseSeconds)
	require.GreaterOrEqual(t, *sample.LastGCPauseSeconds, 0.0)
	require.NotNil(t, sample.ProfileFreeBytes)
	require.Positive(t, *sample.ProfileFreeBytes)
	if sample.ResidentBytes != nil {
		require.Positive(t, *sample.ResidentBytes)
	}

	for _, path := range []string{"", filepath.Join(dir, "private-missing-volume")} {
		observed := sampleHost(t.Context(), path)
		require.Nil(t, observed.ProfileFreeBytes)
		body, err := json.Marshal(observed)
		require.NoError(t, err)
		require.Contains(t, string(body), `"profileFreeBytes":null`)
		require.NotContains(t, string(body), "private-missing-volume")
	}
}

func BenchmarkSampleHost(b *testing.B) {
	dir := b.TempDir()
	b.ReportAllocs()
	for b.Loop() {
		if sampleHost(b.Context(), dir) == nil {
			b.Fatal("missing host sample")
		}
	}
}
