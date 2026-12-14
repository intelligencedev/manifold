//go:build darwin || linux

package desktop

import "golang.org/x/sys/unix"

func availableBytes(path string) uint64 {
	var stat unix.Statfs_t
	if unix.Statfs(path, &stat) != nil {
		return 0
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize)
}
