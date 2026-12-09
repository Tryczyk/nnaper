//go:build !windows

package jobs

import (
	"fmt"
	"syscall"
)

// GetFreeDiskSpace returns available free bytes on the filesystem containing path.
func GetFreeDiskSpace(path string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	if stat.Bsize <= 0 {
		return 0, fmt.Errorf("invalid filesystem block size: %d", stat.Bsize)
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}
