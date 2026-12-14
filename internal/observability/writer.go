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
		r.detailDays.Store(int32(min(7, h.days)))
	}
	defer func() {
		if h != nil {
			h.db.Close()
		}
	}()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var records [32]logRecord
	for {
		select {
		case <-tick.C:
			r.persist(h, nil)
		case item, ok := <-r.queue:
			if !ok {
				return
			}
			n := 0
			flush := func() {
				if n == 0 {
					return
				}
				for _, record := range records[:n] {
					outputs.send(record.line())
				}
				r.persist(h, records[:n])
				n = 0
			}
			// Control messages are barriers. Never batch data across a clear or
			// policy change, even if both arrived during the previous transaction.
			remaining := min(len(r.queue), len(records)-1)
			for {
				if item.control != nil {
					flush()
					h = r.control(home, h, item.control)
				} else {
					records[n] = item.record
					n++
				}
				if remaining == 0 {
					break
				}
				remaining--
				item = <-r.queue
			}
			flush()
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
	if h != nil && h.paused {
		return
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
