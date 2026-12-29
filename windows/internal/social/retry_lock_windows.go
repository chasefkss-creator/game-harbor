package social

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

var retryLockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")
var retryDiskSpace = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

func lockRetryFile(file *os.File) bool {
	var position syscall.Overlapped
	const exclusiveImmediate = 3
	result, _, _ := retryLockFileEx.Call(file.Fd(), exclusiveImmediate, 0, 1, 0, uintptr(unsafe.Pointer(&position)))
	runtime.KeepAlive(file)
	return result != 0
}

func retryFreeBytes(path string) uint64 {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	var free uint64
	ok, _, _ := retryDiskSpace.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&free)), 0, 0)
	if ok == 0 {
		return 0
	}
	return free
}

func retryDiskFull(err error) bool {
	const handleDiskFull = syscall.Errno(39)
	const diskFull = syscall.Errno(112)
	const diskQuotaExceeded = syscall.Errno(1295)
	return errors.Is(err, diskFull) || errors.Is(err, handleDiskFull) || errors.Is(err, diskQuotaExceeded) || errors.Is(err, syscall.ENOSPC)
}
