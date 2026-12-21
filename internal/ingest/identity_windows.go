//go:build windows

package ingest

import (
	"fmt"
	"os"
	"syscall"
)

func platformIdentity(info os.FileInfo) (string, string) {
	stat, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return "windows", fmt.Sprintf("%d", info.ModTime().UnixNano())
	}
	creation := stat.CreationTime.Nanoseconds()
	return "windows", fmt.Sprintf("%d", creation)
}
