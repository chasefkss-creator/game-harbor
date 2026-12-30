package social

import (
	"os"
	"strconv"
	"syscall"
)

func ownProcess(pid int) bool {
	var st syscall.Stat_t
	return syscall.Stat("/proc/"+strconv.Itoa(pid), &st) == nil && int(st.Uid) == os.Geteuid()
}
