package durable

import (
	"context"
	"strings"
	"time"
)

// PriorTiming covers acceptance to the start of a resumed claim. A missing
// result means the store cannot prove a continuous set of input suspensions.
type PriorTiming struct {
	Active, Queued, Input time.Duration
}

const maxTimedClaims = 64

type suspension struct {
	attempt                 int
	start, parked, answered time.Time
}

// Measure only non-overlapping intervals. When an answer races the handler
// returning, the worker was still active until the claim was parked.
func measurePrior(task Task, current Run, prior []suspension) (PriorTiming, bool) {
	if current.TaskID != task.ID || current.Attempt != task.Attempt || current.Attempt < 2 || len(prior) != current.Attempt-1 || task.CreatedAt.IsZero() {
		return PriorTiming{}, false
	}
	var result PriorTiming
	cursor := task.CreatedAt
	for i, part := range prior {
		if part.attempt != i+1 || part.start.Before(cursor) || part.parked.Before(part.start) || part.answered.Before(part.start) {
			return PriorTiming{}, false
		}
		result.Queued += part.start.Sub(cursor)
		result.Active += part.parked.Sub(part.start)
		cursor = part.parked
		if part.answered.After(cursor) {
			result.Input += part.answered.Sub(cursor)
			cursor = part.answered
		}
	}
	if current.StartedAt.Before(cursor) {
		return PriorTiming{}, false
	}
	result.Queued += current.StartedAt.Sub(cursor)
	return result, true
}

// PriorInputTiming reads timestamps only, never the prompt or the answer.
// Ambiguous waits, lease loss, retries and gaps invalidate the split.
func (s *SQLiteStore) PriorInputTiming(ctx context.Context, task Task, current Run, prefix string) (PriorTiming, bool) {
	if task.Attempt < 2 || task.Attempt > maxTimedClaims || prefix == "" {
		return PriorTiming{}, false
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT r.attempt, r.started_at, r.completed_at, w.fired_at
FROM durable_runs r
JOIN durable_tasks t ON t.id=r.task_id
JOIN durable_waits w ON w.task_id=r.task_id AND w.run_id=r.id
WHERE t.id=? AND t.user_id=? AND r.status='waiting'
 AND w.kind='event' AND w.status='fired' AND instr(w.event_name,?)=1
ORDER BY r.attempt LIMIT ?`, task.ID, task.UserID, prefix, task.Attempt)
	if err != nil {
		return PriorTiming{}, false
	}
	defer func() { _ = rows.Close() }()
	prior := make([]suspension, 0, task.Attempt-1)
	for rows.Next() {
		var part suspension
		if err := rows.Scan(&part.attempt, &part.start, &part.parked, &part.answered); err != nil {
			return PriorTiming{}, false
		}
		prior = append(prior, part)
	}
	if rows.Err() != nil {
		return PriorTiming{}, false
	}
	return measurePrior(task, current, prior)
}

// PriorInputTiming provides the same bounded projection for local memory tasks.
func (s *MemoryStore) PriorInputTiming(ctx context.Context, task Task, current Run, prefix string) (PriorTiming, bool) {
	if task.Attempt < 2 || task.Attempt > maxTimedClaims || prefix == "" {
		return PriorTiming{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, ok := s.tasks[task.ID]
	if !ok || stored.UserID != task.UserID {
		return PriorTiming{}, false
	}
	prior := make([]suspension, task.Attempt-1)
	for _, w := range s.waits {
		if ctx.Err() != nil {
			return PriorTiming{}, false
		}
		if w.TaskID != task.ID || w.Kind != WaitKindEvent || w.Status != "fired" || w.FiredAt == nil || !strings.HasPrefix(w.EventName, prefix) {
			continue
		}
		r := s.runs[w.RunID]
		if r.TaskID != task.ID || r.Status != RunStatusWaiting || r.CompletedAt == nil || r.Attempt < 1 || r.Attempt >= task.Attempt || prior[r.Attempt-1].attempt != 0 {
			return PriorTiming{}, false
		}
		prior[r.Attempt-1] = suspension{r.Attempt, r.StartedAt, *r.CompletedAt, *w.FiredAt}
	}
	return measurePrior(task, current, prior)
}
