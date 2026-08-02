package filelock

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLockSerializesCanonicalPath(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "nested", "..", "file.txt")
	firstUnlock := Lock(path)
	acquired := make(chan struct{})
	go func() {
		secondUnlock := Lock(filepath.Clean(path))
		close(acquired)
		secondUnlock()
	}()

	select {
	case <-acquired:
		t.Fatal("second lock acquired before the first lock released")
	default:
	}

	firstUnlock()
	select {
	case <-acquired:
	case <-time.After(time.Second):
		t.Fatal("second lock did not acquire after the first lock released")
	}
}
