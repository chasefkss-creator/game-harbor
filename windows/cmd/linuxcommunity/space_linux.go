package main

import "syscall"

func packFree(dir string) (uint64, error) {
	var stat syscall.Statfs_t
	e := syscall.Statfs(dir, &stat)
	return uint64(stat.Bavail) * uint64(stat.Bsize), e
}
