package durable

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// CheckAttempt checks ownership before starting work outside the durable
// store. Local writes repeat the check under the same lock as the mutation.
// Non-worker callers (including synchronous workflows) have no lease.
func CheckAttempt(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tc, ok := FromContext(ctx)
	if !ok {
		return nil
	}
	checker, ok := tc.Store.(interface {
		checkAttempt(context.Context, string, string) error
	})
	if !ok {
		return ErrInvalidState
	}
	return checker.checkAttempt(ctx, tc.Task.ID, tc.Run.ID)
}

func (s *MemoryStore) checkAttempt(ctx context.Context, taskID, runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _, err := s.activeRunLocked(ctx, taskID, runID)
	return err
}

func (s *MemoryStore) checkWriterLocked(ctx context.Context, taskID string) error {
	tc, ok := FromContext(ctx)
	if !ok {
		return nil
	}
	_, _, err := s.activeRunLocked(ctx, taskID, tc.Run.ID)
	return err
}

func (s *SQLiteStore) checkAttempt(ctx context.Context, taskID, runID string) error {
	_, err := sqliteActiveRun(ctx, s.db, taskID, runID)
	return err
}

type attemptReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func sqliteActiveRun(ctx context.Context, db attemptReader, taskID, runID string) (string, error) {
	var status string
	var until sql.NullTime
	var worker string
	err := db.QueryRowContext(ctx, `
SELECT t.status, r.lease_until, COALESCE(r.worker_id,'')
FROM durable_tasks t LEFT JOIN durable_runs r
ON r.task_id=t.id AND r.id=? AND r.status='running'
WHERE t.id=?`, runID, taskID).Scan(&status, &until, &worker)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", ErrTaskNotFound
	case err != nil:
		return "", err
	case TaskStatus(status) == TaskStatusCancelled:
		return "", ErrCancelled
	case TaskStatus(status) != TaskStatusRunning || !until.Valid:
		return "", ErrStaleRun
	}
	return worker, validateLease(ctx, taskID, runID, worker, until.Time)
}

func validateLease(ctx context.Context, taskID, runID, workerID string, until time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if tc, ok := FromContext(ctx); ok && (tc.Task.ID != taskID || tc.Run.ID != runID || tc.Run.TaskID != taskID || tc.Run.WorkerID != workerID) {
		return ErrStaleRun
	}
	if !until.After(time.Now()) {
		return ErrStaleRun
	}
	return nil
}

// Acquire the write lock before checking time. A blocked writer must not
// renew a lease based on the time at which it began waiting for the lock.
func sqliteLockRun(ctx context.Context, tx *sql.Tx, taskID, runID string) (string, error) {
	if _, err := tx.ExecContext(ctx, "UPDATE durable_tasks SET updated_at=updated_at WHERE id=?", taskID); err != nil {
		return "", err
	}
	return sqliteActiveRun(ctx, tx, taskID, runID)
}

func sqliteLockWriter(ctx context.Context, tx *sql.Tx, taskID string) error {
	tc, ok := FromContext(ctx)
	if !ok {
		return nil
	}
	_, err := sqliteLockRun(ctx, tx, taskID, tc.Run.ID)
	return err
}
