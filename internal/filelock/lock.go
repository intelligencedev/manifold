// Package filelock serializes in-process file mutations by canonical path.
package filelock

import (
	"path/filepath"
	"sort"
	"sync"
)

var locks sync.Map

// Lock acquires every requested path in a stable order and returns an unlock
// function. Stable ordering prevents deadlocks for multi-file mutations.
func Lock(paths ...string) func() {
	unique := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if path == "" {
			continue
		}
		unique[filepath.Clean(path)] = struct{}{}
	}
	keys := make([]string, 0, len(unique))
	for key := range unique {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	acquired := make([]*sync.Mutex, 0, len(keys))
	for _, key := range keys {
		value, _ := locks.LoadOrStore(key, &sync.Mutex{})
		lock := value.(*sync.Mutex)
		lock.Lock()
		acquired = append(acquired, lock)
	}
	return func() {
		for i := len(acquired) - 1; i >= 0; i-- {
			acquired[i].Unlock()
		}
	}
}
