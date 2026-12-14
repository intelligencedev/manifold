package observability

import (
	"context"
	"time"

	"manifold/internal/signals"
)

// RunCompletion holds only a durable identity and terminal timing and outcome.
// It cannot carry task arguments, results, provider data or error text.
type RunCompletion struct {
	ID  string
	At  time.Time
	End signals.RunEnded
}

// ReconcileRuns submits at most one bounded batch to the profile writer.
// Replayed events preserve their original time and never enter rotating logs.
func (r *LogRecorder) ReconcileRuns(ctx context.Context, batch []RunCompletion) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(batch) > 256 {
		return ErrQuery
	}
	records := make([]logRecord, 0, len(batch))
	now := time.Now().UTC()
	for _, entry := range batch {
		if entry.ID == "" || entry.At.IsZero() || entry.At.After(now) {
			return ErrQuery
		}
		c := signals.Correlation{Operation: signals.OperationChat, RunID: entry.ID, TaskID: entry.ID}
		record, ok := signalRecord(signals.WithCorrelation(ctx, c), entry.End)
		if !ok {
			return ErrQuery
		}
		record.Time = entry.At.UTC()
		records = append(records, record)
	}
	_, err := r.historyRequest(ctx, &historyCommand{action: "reconcile", records: records})
	return err
}

// A matching start receipt is required in the same transaction as the insert.
// This excludes unobserved runs and ensures a clear or retention change cannot
// be undone by a durable replay. storeRecord deduplicates concurrent endings.
func (h *history) reconcile(ctx context.Context, records []logRecord) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	for _, record := range records {
		var missing bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM receipt WHERE key=? AND at<=?)
   AND NOT EXISTS(SELECT 1 FROM receipt WHERE key=?)`,
			string(signals.NameRunStarted)+"/"+record.Run, record.Time.UnixMicro(), factKey(record)).Scan(&missing)
		if err != nil {
			return err
		}
		if missing {
			if err := storeRecord(ctx, tx, now, record, h.days, h.paused); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
