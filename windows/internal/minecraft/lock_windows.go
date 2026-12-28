package minecraft

import (
	"os"
	"syscall"
	"unsafe"
)

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

func lockFile(file *os.File) error {
	var position syscall.Overlapped
	const exclusiveImmediate = 3
	result, _, err := lockFileEx.Call(file.Fd(), exclusiveImmediate, 0, 1, 0, uintptr(unsafe.Pointer(&position)))
	if result == 0 {
		return err
	}
	return nil
}
