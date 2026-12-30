package launcher

import (
	"os/exec"
	"syscall"
)

// Do not hide the actual game window, just avoid allocating a console.
func configureProcess(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
}
