package observability

import (
	"context"
	"time"

	"manifold/internal/signals"
)

// NewDesktopRecorder starts a single background writer for this profile.
// No database access is on the launch or provider request path.
func NewDesktopRecorder(home string) *LogRecorder {
	r := makeRecorder()
	r.desktop = true
	go r.writeDesktop(home)
	return r
}

func (r *LogRecorder) writeDesktop(home string) {
	defer close(r.done)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	h, err := openHistory(ctx, home)
	cancel()
	if err != nil {
		r.degraded.Store(true)
	} else {
		r.history.Store(h)
		defer h.db.Close()
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var records [32]logRecord
	for {
		select {
		case <-tick.C:
			r.persist(h, nil)
		case record, ok := <-r.queue:
			if !ok {
				return
			}
			records[0] = record
			n := 1
			// Use the current queue length as an upper bound. There is only
			// one consumer, so draining a burst never waits for another event.
			for range min(len(r.queue), len(records)-1) {
				records[n] = <-r.queue
				n++
			}
			for _, item := range records[:n] {
				outputs.send(item.line())
			}
			r.persist(h, records[:n])
		}
	}
}

func (r *LogRecorder) persist(h *history, batch []logRecord) {
	if h != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
		err := h.write(ctx, time.Now().UTC(), batch)
		cancel()
		if err == nil {
			if h.evicted {
				r.degraded.Store(true)
			}
			return
		}
		r.degraded.Store(true)
	}
	// Keep a bounded diagnostic tail even with a read-only or corrupt profile.
	r.recentMu.Lock()
	defer r.recentMu.Unlock()
	for _, record := range batch {
		if len(r.recent) == 128 {
			copy(r.recent, r.recent[1:])
			r.recent = r.recent[:127]
			r.dropped.Add(1)
		}
		r.recent = append(r.recent, record)
	}
}

func reserveTerminalSpace(r logRecord) bool {
	switch r.Event {
	case signals.NameRunEnded, signals.NameLaunchEnded, signals.NameAttemptEnded:
		return false
	}
	return r.Error == ""
}
