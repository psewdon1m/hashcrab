//go:build !windows

package ops

import (
	"fmt"
	"syscall"
)

func DiskUsagePercent(path string) (int, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	if stat.Blocks == 0 {
		return 0, fmt.Errorf("filesystem reports zero blocks")
	}
	used := stat.Blocks - stat.Bfree
	return int((used*100 + stat.Blocks - 1) / stat.Blocks), nil
}
