//go:build !windows

package usecase

import "syscall"

func diskSpace(path string) (free, total int64, ok bool) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, false
	}
	// Multiply in uint64: Bsize is int64 on Linux but uint32 on
	// Darwin/BSD, so this conversion is real on every platform.
	blockSize := uint64(stat.Bsize) // #nosec G115 -- a filesystem block size is positive
	// #nosec G115 -- block counts times block size fit int64 on supported platforms
	return int64(stat.Bavail * blockSize), int64(stat.Blocks * blockSize), true
}

func platformMemoryMB() int { return 0 }
