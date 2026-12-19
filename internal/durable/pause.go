package durable

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/rs/zerolog/log"
)

// Run errors that mark why a worker stopped executing a run that has not
// ended. The task is queued again in each case.
const (
	RunErrorLeaseExpired  = "lease expired"
	RunErrorWorkerStopped = runReleasedError
	RunErrorPaused        = "paused for system sleep"
)

// ErrPaused is the cancellation cause of a handler stopped by [Worker.Pause].
var ErrPaused = errors.New("durable worker paused")

// CheckpointReplacer stores a value that changes while a task runs, such as a
// retry ledger. Unlike SaveCheckpoint it overwrites. The writer must own the
// task, as for any checkpoint.
type CheckpointReplacer interface {
	ReplaceCheckpoint(ctx context.Context, taskID, stepKey string, value json.RawMessage) error
}

// runReleaser returns a running run to the queue without failing its task.
type runReleaser interface {
	ReleaseRun(ctx context.Context, taskID, runID, reason string) error
}

// priorRunReader reports why the run before attempt stopped.
type priorRunReader interface {
	PriorRunError(ctx context.Context, taskID string, attempt int) (string, error)
}

func (s *MemoryStore) ReplaceCheckpoint(ctx context.Context, taskID, stepKey string, value json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[taskID]; !ok {
		return ErrTaskNotFound
	}
	if err := s.checkWriterLocked(ctx, taskID); err != nil {
		return err
	}
	s.checkpoints[checkpointKey(taskID, stepKey)] = append(json.RawMessage(nil), value...)
	return nil
}

func (s *SQLiteStore) ReplaceCheckpoint(ctx context.Context, taskID, stepKey string, value json.RawMessage) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := sqliteLockWriter(ctx, tx, taskID); err != nil {
		return err
	}
	now := time.Now().UTC()
	res, err := tx.ExecContext(ctx, `
INSERT INTO durable_checkpoints(task_id, step_key, result, created_at, updated_at)
SELECT ?, ?, ?, ?, ? WHERE EXISTS(SELECT 1 FROM durable_tasks WHERE id=?)
ON CONFLICT(task_id, step_key) DO UPDATE SET result = excluded.result, updated_at = excluded.updated_at
`, taskID, stepKey, string(nullJSON(value)), now, now, taskID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrTaskNotFound
	}
	return tx.Commit()
}

func (s *MemoryStore) ReleaseRun(ctx context.Context, taskID, runID, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, run, err := s.activeRunLocked(ctx, taskID, runID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	run.Status, run.Error, run.CompletedAt = RunStatusFailed, reason, &now
	s.runs[runID] = run
	task.Status, task.AvailableAt, task.UpdatedAt = TaskStatusQueued, now, now
	s.tasks[taskID] = task
	return nil
}

func (s *SQLiteStore) ReleaseRun(ctx context.Context, taskID, runID, reason string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := sqliteLockRun(ctx, tx, taskID, runID); err != nil {
		return err
	}
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `UPDATE durable_tasks SET status = 'queued', available_at = ?, updated_at = ? WHERE id = ?`, now, now, taskID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE durable_runs SET status = 'failed', error = ?, completed_at = ? WHERE id = ? AND task_id = ?`, reason, now, runID, taskID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *MemoryStore) PriorRunError(_ context.Context, taskID string, attempt int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, run := range s.runs {
		if run.TaskID == taskID && run.Attempt == attempt-1 {
			return run.Error, nil
		}
	}
	return "", nil
}

func (s *SQLiteStore) PriorRunError(ctx context.Context, taskID string, attempt int) (string, error) {
	var text string
	err := s.db.QueryRowContext(ctx, `SELECT error FROM durable_runs WHERE task_id = ? AND attempt = ? ORDER BY started_at DESC LIMIT 1`, taskID, attempt-1).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return text, err
}

// Pause stops every running handler and stops claiming until [Worker.Resume].
// A stopped run returns to the queue and continues from its checkpoints; it
// does not fail and does not use up a retry. Call it before the computer
// sleeps: a suspended process cannot renew a lease, and a request left open
// across sleep is billed and then lost.
func (w *Worker) Pause() {
	if w == nil {
		return
	}
	w.activeMu.Lock()
	w.paused = true
	var cancels []context.CancelFunc
	for _, runs := range w.active {
		for runID, cancel := range runs {
			if w.pausedRuns == nil {
				w.pausedRuns = map[string]bool{}
			}
			w.pausedRuns[runID] = true
			cancels = append(cancels, cancel)
		}
	}
	w.activeMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// Resume lets a paused worker claim again.
func (w *Worker) Resume() {
	if w == nil {
		return
	}
	w.activeMu.Lock()
	w.paused = false
	w.activeMu.Unlock()
}

// Paused reports whether the worker is paused.
func (w *Worker) Paused() bool {
	if w == nil {
		return false
	}
	w.activeMu.Lock()
	defer w.activeMu.Unlock()
	return w.paused
}

// pauseClaimed marks a run claimed while the worker was being paused.
func (w *Worker) pauseClaimed(runID string) bool {
	w.activeMu.Lock()
	defer w.activeMu.Unlock()
	if !w.paused {
		return false
	}
	if w.pausedRuns == nil {
		w.pausedRuns = map[string]bool{}
	}
	w.pausedRuns[runID] = true
	return true
}

// takePaused reports, once, whether Pause stopped the run.
func (w *Worker) takePaused(runID string) bool {
	w.activeMu.Lock()
	defer w.activeMu.Unlock()
	paused := w.pausedRuns[runID]
	delete(w.pausedRuns, runID)
	return paused
}

// release queues a paused run again. It reports false when the store cannot,
// and the caller then falls back to the ordinary failure path.
func (w *Worker) release(ctx context.Context, task Task, run Run) bool {
	releaser, ok := w.store.(runReleaser)
	if !ok {
		return false
	}
	if err := releaser.ReleaseRun(ctx, task.ID, run.ID, RunErrorPaused); err != nil {
		log.Warn().Err(err).Str("task_id", task.ID).Msg("durable_release_paused_run_failed")
		return false
	}
	if w.onInterrupt != nil {
		w.onInterrupt(ctx, task, RunErrorPaused)
	}
	return true
}

// reportReclaim tells the observer why the previous run of a reclaimed task
// stopped, when it was lost rather than finished.
func (w *Worker) reportReclaim(ctx context.Context, task Task) {
	if w.onInterrupt == nil || task.Attempt < 2 {
		return
	}
	reader, ok := w.store.(priorRunReader)
	if !ok {
		return
	}
	reason, err := reader.PriorRunError(ctx, task.ID, task.Attempt)
	if err != nil {
		return
	}
	if reason == RunErrorLeaseExpired || reason == RunErrorWorkerStopped {
		w.onInterrupt(ctx, task, reason)
	}
}
