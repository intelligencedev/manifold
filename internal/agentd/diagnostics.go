package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"manifold/internal/observability"
	"manifold/internal/signals"
)

func (a *app) registerDiagnostics(mux *http.ServeMux) {
	recorder, ok := a.recorder.(*observability.LogRecorder)
	if !ok || !a.singleUser || a.accessToken == "" {
		return
	}
	mux.HandleFunc("GET /api/diagnostics/overview", func(w http.ResponseWriter, r *http.Request) {
		data, err := recorder.Overview(r.Context(), r.URL.Query().Get("window"))
		if err != nil {
			writeDiagnostics(w, nil, err)
			return
		}
		reply := struct {
			observability.Snapshot
			Queue  *queueHealth        `json:"queue"`
			Memory *memoryMetricTotals `json:"memory"`
		}{Snapshot: data}
		if a.durableStore != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 250*time.Millisecond)
			queues, err := a.durableStore.QueueStats(ctx)
			cancel()
			if err == nil {
				reply.Queue = &queueHealth{}
				for _, q := range queues {
					reply.Queue.Queued += q.Queued
					reply.Queue.Running += q.Running
					reply.Queue.Waiting += q.Waiting
				}
			}
		}
		for _, source := range a.memoryMetrics {
			if source.Source() != "process" {
				continue
			}
			if local, _, err := source.MemoryMetrics(r.Context(), systemUserID, data.AsOf.Sub(data.RequestedStart)); err == nil {
				reply.Memory = &local.Totals
			}
			break
		}
		writeDiagnostics(w, reply, nil)
	})
	mux.HandleFunc("GET /api/diagnostics/events", func(w http.ResponseWriter, r *http.Request) {
		values := r.URL.Query()
		limit, err := strconv.Atoi(values.Get("limit"))
		if err != nil {
			writeDiagnostics(w, nil, observability.ErrQuery)
			return
		}
		page, err := recorder.Events(r.Context(), observability.EventQuery{
			Window: values.Get("window"), Kind: signals.Name(values.Get("kind")), Run: values.Get("run"), Cursor: values.Get("cursor"), Limit: limit,
		})
		writeDiagnostics(w, page, err)
	})
}

func writeDiagnostics(w http.ResponseWriter, data any, err error) {
	w.Header().Set("Cache-Control", "no-store")
	if errors.Is(err, observability.ErrQuery) {
		http.Error(w, "Invalid diagnostics filter", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "Local history unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}

type queueHealth struct {
	Queued  int64 `json:"queued"`
	Running int64 `json:"running"`
	Waiting int64 `json:"waiting"`
}
