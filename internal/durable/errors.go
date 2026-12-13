package durable

import "errors"

var (
	ErrNotFound        = errors.New("durable task not found")
	ErrTaskNotFound    = ErrNotFound
	ErrTaskExists      = errors.New("durable task already exists")
	ErrNoRunnableTasks = errors.New("no runnable durable tasks")
	ErrHandlerNotFound = errors.New("durable handler not found")
	ErrSuspended       = errors.New("durable task suspended")
	ErrCancelled       = errors.New("durable task cancelled")
	ErrInvalidState    = errors.New("durable task state does not allow this operation")
	// ErrStaleRun rejects a write from an attempt that no longer owns its task,
	// for example after its lease expired and another worker claimed the task.
	ErrStaleRun = errors.New("durable run no longer owns the task")
	ErrDeadlock = errors.New("durable child wait would deadlock")
)
