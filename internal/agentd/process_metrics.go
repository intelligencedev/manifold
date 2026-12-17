package agentd

import (
	"context"
	"time"

	"manifold/internal/agent/memory"
	llmpkg "manifold/internal/llm"
)

type memoryMetricsProvider interface {
	MemoryMetrics(ctx context.Context, userID int64, window time.Duration) (memoryMetricsSnapshot, time.Duration, error)
	Source() string
}

type memoryMetricTotals struct {
	Searches         int64   `json:"searches"`
	Hits             int64   `json:"hits"`
	AvgHitsPerSearch float64 `json:"avgHitsPerSearch"`
	Evolves          int64   `json:"evolves"`
	EvolveErrors     int64   `json:"evolveErrors"`
	SmartMerges      int64   `json:"smartMerges"`
	Pruned           int64   `json:"pruned"`
}

type memoryLatencyMetrics struct {
	AvgMs float64 `json:"avgMs,omitempty"`
}

type memorySizeMetric struct {
	User    string `json:"user"`
	Session string `json:"session"`
	Size    int64  `json:"size"`
}

type memoryReasonMetric struct {
	Reason string `json:"reason"`
	Count  int64  `json:"count"`
}

type memoryResultMetric struct {
	Result string `json:"result"`
	Count  int64  `json:"count"`
}

type memoryMetricsSnapshot struct {
	Totals          memoryMetricTotals   `json:"totals"`
	Latency         memoryLatencyMetrics `json:"latency"`
	Sizes           []memorySizeMetric   `json:"sizes"`
	PrunedByReason  []memoryReasonMetric `json:"prunedByReason"`
	EvolvesByResult []memoryResultMetric `json:"evolvesByResult"`
	Warnings        []string             `json:"warnings,omitempty"`
}

type processTokenMetrics struct{}

func (processTokenMetrics) TokenTotals(_ context.Context, window time.Duration) ([]llmpkg.TokenTotal, time.Duration, error) {
	totals, applied := llmpkg.TokenTotalsForWindow(window)
	return totals, applied, nil
}

func (processTokenMetrics) TokenTotalsForUser(context.Context, int64, time.Duration) ([]llmpkg.TokenTotal, time.Duration, error) {
	return nil, 0, nil
}

func (processTokenMetrics) Source() string { return "process" }

type processMemoryMetrics struct{}

func (processMemoryMetrics) Source() string { return "process" }

func (processMemoryMetrics) MemoryMetrics(_ context.Context, userID int64, window time.Duration) (memoryMetricsSnapshot, time.Duration, error) {
	local, applied := memory.LocalTelemetryForWindow(userID, window)
	snapshot := memoryMetricsSnapshot{
		Totals: memoryMetricTotals{
			Searches:         local.Totals.Searches,
			Hits:             local.Totals.Hits,
			AvgHitsPerSearch: local.Totals.AvgHitsPerSearch,
			Evolves:          local.Totals.Evolves,
			EvolveErrors:     local.Totals.EvolveErrors,
			SmartMerges:      local.Totals.SmartMerges,
			Pruned:           local.Totals.Pruned,
		},
		Latency: memoryLatencyMetrics{AvgMs: local.Latency.AvgMs},
	}
	for _, size := range local.Sizes {
		snapshot.Sizes = append(snapshot.Sizes, memorySizeMetric{User: size.User, Session: size.Session, Size: size.Size})
	}
	for _, reason := range local.PrunedByReason {
		snapshot.PrunedByReason = append(snapshot.PrunedByReason, memoryReasonMetric{Reason: reason.Reason, Count: reason.Count})
	}
	for _, result := range local.EvolvesByResult {
		snapshot.EvolvesByResult = append(snapshot.EvolvesByResult, memoryResultMetric{Result: result.Result, Count: result.Count})
	}
	return snapshot, applied, nil
}
