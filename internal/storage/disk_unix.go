//go:build !windows

package storage

import "golang.org/x/sys/unix"

// freeDisk is what a user other than root can still write at path.
func freeDisk(path string) (int64, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return 0, err
	}
	return int64(s.Bavail) * int64(s.Bsize), nil
}
