package observability

import (
	"context"
	"errors"
	"time"
)

type delivery struct {
	record  logRecord
	control *historyCommand
}

type historyCommand struct {
	records []logRecord
	ctx     context.Context
	action  string
	days    int
	paused  bool
	reply   chan historyReply
}

type historyReply struct {
	status HistoryStatus
	err    error
}

// HistoryStatus contains local measurements only. Bytes counts allocated
// SQLite pages, including free pages that are reused after a purge.
type HistoryStatus struct {
	LogFiles     int    `json:"logFiles"`
	LogBytes     int64  `json:"logBytes"`
	LogAvailable bool   `json:"logAvailable"`
	Available    bool   `json:"available"`
	Degraded     bool   `json:"degraded"`
	Days         int    `json:"days"`
	Paused       bool   `json:"paused"`
	Bytes        int64  `json:"bytes"`
	Events       int64  `json:"events"`
	Observations int64  `json:"observations"`
	Dropped      uint64 `json:"dropped"`
}

var errHistory = errors.New("local diagnostic history unavailable")

func validDays(days int) bool { return days == 1 || days == 7 || days == 30 }

// History serializes status, update, clear and retry with queued records.
// A cancelled waiter never blocks shutdown or the background writer.
func (r *LogRecorder) History(ctx context.Context, action string, days int, paused bool) (HistoryStatus, error) {
	if err := ctx.Err(); err != nil {
		return HistoryStatus{}, err
	}
	switch action {
	case "status", "clear", "retry":
	case "update":
		if !validDays(days) {
			return HistoryStatus{}, ErrQuery
		}
	default:
		return HistoryStatus{}, ErrQuery
	}
	return r.historyRequest(ctx, &historyCommand{action: action, days: days, paused: paused})
}

func (r *LogRecorder) historyRequest(ctx context.Context, cmd *historyCommand) (HistoryStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd.ctx, cmd.reply = ctx, make(chan historyReply, 1)
	r.mu.RLock()
	if !r.desktop || r.closed {
		r.mu.RUnlock()
		return HistoryStatus{}, errHistory
	}
	select {
	case r.queue <- delivery{control: cmd}:
		r.mu.RUnlock()
	default:
		r.mu.RUnlock()
		return HistoryStatus{}, errHistory
	}
	select {
	case <-ctx.Done():
		return HistoryStatus{}, ctx.Err()
	case result := <-cmd.reply:
		return result.status, result.err
	}
}

func (r *LogRecorder) control(home string, h *history, c *historyCommand) *history {
	var reply historyReply
	defer func() { c.reply <- reply }()
	if c.ctx.Err() != nil {
		reply.err = c.ctx.Err()
		return h
	}
	if c.action == "retry" && h == nil {
		var err error
		h, err = openHistory(c.ctx, home)
		if err != nil {
			reply.err = errHistory
			return nil
		}
		r.history.Store(h)
	}
	// Clear must discard pending records. Other policy changes flush them
	// under the previous policy before the new one becomes visible.
	if h != nil && (c.action == "retry" || c.action == "update" && len(r.recent) > 0) {
		if err := r.writePending(c.ctx, h, nil); err != nil {
			reply.err = errHistory
			return h
		}
		if c.action == "retry" {
			r.degraded.Store(h.evicted)
		}
	}
	if c.action == "reconcile" {
		if h == nil || h.reconcile(c.ctx, c.records) != nil {
			reply.err = errHistory
		}
		return h
	}
	reply.status = HistoryStatus{Available: h != nil, Dropped: r.Dropped(), Degraded: r.degraded.Load()}
	reply.status.LogFiles, reply.status.LogBytes, reply.status.LogAvailable = outputs.logUsage()
	if h == nil {
		if c.action != "status" {
			reply.err = errHistory
		}
		return h
	}
	if c.action == "update" || c.action == "clear" {
		if err := h.change(c.ctx, time.Now().UTC(), c.days, c.paused, c.action == "clear"); err != nil {
			reply.err = errHistory
			return h
		}
		r.recentMu.Lock()
		clear(r.recent)
		r.recent = nil
		r.recentMu.Unlock()
	}
	r.detailDays.Store(int32(min(h.days, 7)))
	s := &reply.status
	s.Days, s.Paused = h.days, h.paused
	err := h.db.QueryRowContext(c.ctx, "SELECT page_count*page_size,(SELECT count(*) FROM detail),(SELECT coalesce(sum(n),0) FROM bucket) FROM pragma_page_count,pragma_page_size").Scan(&s.Bytes, &s.Events, &s.Observations)
	if err != nil {
		reply.err = errHistory
	}
	return h
}

func (h *history) loadRetention(ctx context.Context) error {
	var paused int
	if err := h.db.QueryRowContext(ctx, "SELECT days,paused FROM retention WHERE id=1").Scan(&h.days, &paused); err != nil {
		return err
	}
	if !validDays(h.days) || paused < 0 || paused > 1 {
		return errHistory
	}
	h.paused = paused == 1
	return nil
}

func (h *history) change(ctx context.Context, now time.Time, days int, paused, purge bool) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if purge {
		for _, q := range []string{"DELETE FROM span", "DELETE FROM detail", "DELETE FROM bucket", "DELETE FROM estimate", "DELETE FROM coverage", "DELETE FROM receipt"} {
			if _, err = tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
	} else {
		result, err := tx.ExecContext(ctx, "UPDATE retention SET days=?,paused=? WHERE id=1", days, paused)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errHistory
		}
		if err = expire(ctx, tx, now, days); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if !purge {
		h.days, h.paused = days, paused
	}
	h.sampled = time.Time{}
	h.cleaned = now
	return nil
}
