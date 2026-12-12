//go:build linux || darwin

package service

import "syscall"

func storageSpace(path string) (*uint64, *uint64) {
	var stat syscall.Statfs_t
	if path == "" || syscall.Statfs(path, &stat) != nil || stat.Bsize <= 0 {
		return nil, nil
	}
	size := uint64(stat.Bsize)
	free, total := stat.Bavail*size, stat.Blocks*size
	return &free, &total
}
