//go:build windows

package ops

import (
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	getDiskFreeSpaceEx = kernel32.NewProc("GetDiskFreeSpaceExW")
)

func DiskUsagePercent(path string) (int, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, err
	}
	root := filepath.VolumeName(abs) + `\`
	pointer, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return 0, err
	}
	var freeAvailable, total, free uint64
	ok, _, callErr := getDiskFreeSpaceEx.Call(
		uintptr(unsafe.Pointer(pointer)), uintptr(unsafe.Pointer(&freeAvailable)),
		uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&free)),
	)
	if ok == 0 {
		return 0, callErr
	}
	if total == 0 {
		return 0, fmt.Errorf("filesystem reports zero bytes")
	}
	return int(((total-free)*100 + total - 1) / total), nil
}
