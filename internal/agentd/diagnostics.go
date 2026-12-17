package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"manifold/internal/browser"
	"manifold/internal/durable"
	"manifold/internal/observability"
	"manifold/internal/profile"
	"manifold/internal/signals"
)

func (a *app) registerDiagnostics(mux *http.ServeMux) {
	recorder, ok := a.recorder.(*observability.LogRecorder)
	if !ok || !a.singleUser || a.accessToken == "" {
		return
	}
	mux.HandleFunc("POST /api/diagnostics/visible", a.firstVisible)
	mux.HandleFunc("GET /api/diagnostics/overview", func(w http.ResponseWriter, r *http.Request) {
		data, err := recorder.Overview(r.Context(), r.URL.Query().Get("window"))
		if err != nil {
			writeDiagnostics(w, nil, err)
			return
		}
		reply := struct {
			observability.Snapshot
			Host          *hostSample         `json:"host"`
			PendingInputs *int64              `json:"pendingInputs"`
			ActiveRuns    *int64              `json:"activeRuns"`
			BrowserGrants *int                `json:"browserGrants"`
			Queue         *queueHealth        `json:"queue"`
			Memory        *memoryMetricTotals `json:"memory"`
		}{Snapshot: data}
		dir, _ := profile.Directory()
		reply.Host = sampleHost(r.Context(), dir)
		if count, ok := browser.ActiveGrants(a.browserChat, a.chromeBrowser, a.safariSessions); ok {
			reply.BrowserGrants = &count
		}
		// Current activity is independent of the selected history window.
		// A failed durable lookup must not present a misleading zero.
		if a.durableStore == nil {
			n := a.liveChats.Load()
			reply.ActiveRuns = &n
		}
		if a.durableStore != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 250*time.Millisecond)
			if reader, ok := a.durableStore.(interface {
				Activity(context.Context, int64, string, string, string) (durable.OwnerActivity, error)
			}); ok {
				if count, err := reader.Activity(ctx, systemUserID, durableChatQueue, durableChatRunTaskName, durableChatInputAnswerEvent("")); err == nil {
					reply.Queue = &queueHealth{Queued: count.Queued, Running: count.Running, Waiting: count.Waiting}
					reply.PendingInputs = &count.PendingEvents
					n := a.liveChats.Load() + count.Tasks
					reply.ActiveRuns = &n
				}
			}
			cancel()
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
			Outcome: signals.Outcome(values.Get("outcome")), Window: values.Get("window"), Kind: signals.Name(values.Get("kind")), Run: values.Get("run"), Cursor: values.Get("cursor"), Level: values.Get("level"), Limit: limit,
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

// Both timestamps are on the WebView's monotonic clock. Never accept a
// metric label or free text from a page. The receipt key deduplicates retries.
func (a *app) firstVisible(w http.ResponseWriter, r *http.Request) {
	var sample struct {
		Run          string               `json:"run"`
		Milliseconds *int64               `json:"milliseconds"`
		Mode         signals.ResponseMode `json:"mode"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	dec.DisallowUnknownFields()
	if dec.Decode(&sample) != nil || dec.Decode(new(any)) != io.EOF || !signals.ValidID(sample.Run) || sample.Milliseconds == nil || *sample.Milliseconds < 0 || *sample.Milliseconds > int64(24*time.Hour/time.Millisecond) || (sample.Mode != signals.ModeStreamed && sample.Mode != signals.ModeNonStream) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if a.durableStore == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	task, ok, err := a.durableStore.GetTask(r.Context(), systemUserID, sample.Run)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !ok || task.Name != durableChatRunTaskName || task.Queue != durableChatQueue || task.ParentTaskID != "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	ctx := chatRunContext(r.Context(), task.ID)
	a.recorder.Record(ctx, signals.RunFirstVisible{Duration: time.Duration(*sample.Milliseconds) * time.Millisecond, Mode: sample.Mode})
	w.WriteHeader(http.StatusNoContent)
}
