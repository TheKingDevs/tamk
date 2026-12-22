//go:build windows

package usecase

import (
	"syscall"
	"unsafe"
)

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	getDiskFreeSpaceExW  = kernel32.NewProc("GetDiskFreeSpaceExW")
	globalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
)

func diskSpace(path string) (free, total int64, ok bool) {
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, false
	}
	var freeAvailable, totalBytes, totalFree uint64
	result, _, _ := getDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(pathPtr)),
		uintptr(unsafe.Pointer(&freeAvailable)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if result == 0 {
		return 0, 0, false
	}
	// #nosec G115 -- disk sizes fit int64 on supported platforms
	return int64(freeAvailable), int64(totalBytes), true
}

func platformMemoryMB() int {
	type memoryStatus struct {
		Length               uint32
		MemoryLoad           uint32
		TotalPhys            uint64
		AvailPhys            uint64
		TotalPageFile        uint64
		AvailPageFile        uint64
		TotalVirtual         uint64
		AvailVirtual         uint64
		AvailExtendedVirtual uint64
	}
	status := memoryStatus{Length: uint32(unsafe.Sizeof(memoryStatus{}))}
	result, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status)))
	if result == 0 {
		return 0
	}
	// #nosec G115 -- physical memory in MB fits int
	return int(status.TotalPhys / (1024 * 1024))
}
