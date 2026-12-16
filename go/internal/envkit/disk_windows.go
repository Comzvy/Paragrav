//go:build windows

package envkit

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeSpaceEx = kernel32.NewProc("GetDiskFreeSpaceExW")
)

func getDiskUsage(dir string) (total, used, free uint64, err error) {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, 0, err
	}
	var freeBytesAvail, totalBytes, totalFreeBytes uint64
	r1, _, e1 := procGetDiskFreeSpaceEx.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeBytesAvail)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFreeBytes)),
	)
	if r1 == 0 {
		return 0, 0, 0, e1
	}
	total = totalBytes
	free = freeBytesAvail
	if total >= totalFreeBytes {
		used = total - totalFreeBytes
	}
	return total, used, free, nil
}

func isDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".agy-preflight-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}
