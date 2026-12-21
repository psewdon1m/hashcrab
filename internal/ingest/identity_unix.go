//go:build !windows

package ingest

import (
	"fmt"
	"os"
	"syscall"
)

func platformIdentity(info os.FileInfo) (string, string) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "unknown", fmt.Sprintf("%d", info.ModTime().UnixNano())
	}
	return fmt.Sprintf("%d", stat.Dev), fmt.Sprintf("%d", stat.Ino)
}
