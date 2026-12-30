//go:build !linux && !windows

package social

func ownProcess(int) bool { return false }
