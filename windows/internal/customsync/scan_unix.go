//go:build unix

package customsync

import (
	"os"
	"syscall"
)

// A racing replacement with a FIFO must not leave the scanner blocked.
const scanOpenFlags = syscall.O_NONBLOCK

func scanReparse(os.FileInfo) bool { return false }

func scanSingle(_ *os.Root, _ string, info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink == 1
}
