//go:build darwin || linux

package profile

import "golang.org/x/sys/unix"

// AvailableBytes reports space usable by this user on the volume containing path.
func AvailableBytes(path string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}
