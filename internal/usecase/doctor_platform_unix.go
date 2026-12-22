//go:build !windows

package usecase

import "syscall"

func diskSpace(path string) (free, total int64, ok bool) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, false
	}
	// #nosec G115 -- block counts times block size fit int64 on supported platforms
	return int64(stat.Bavail) * int64(stat.Bsize), int64(stat.Blocks) * int64(stat.Bsize), true
}

func platformMemoryMB() int { return 0 }
