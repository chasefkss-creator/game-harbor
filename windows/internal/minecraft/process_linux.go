package minecraft

import (
	"os/exec"
	"syscall"
)

func isolateConsole(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// The Linux host uses its Python service supervisor for health monitoring.
func (h *Host) monitor(run *session, pid int, dir string, ramGB int) {}
