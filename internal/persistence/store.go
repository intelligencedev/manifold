package persistence

import (
	"errors"
)

var (
	// ErrNotFound indicates the requested record does not exist.
	ErrNotFound = errors.New("persistence: not found")
	// ErrForbidden indicates the caller is not authorized to access the record.
	ErrForbidden = errors.New("persistence: forbidden")
	// ErrRevisionConflict indicates optimistic concurrency failure (stale revision).
	ErrRevisionConflict = errors.New("persistence: revision conflict")
)
