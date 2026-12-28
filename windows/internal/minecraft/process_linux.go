package minecraft

import (
	"os/exec"
	"syscall"
)

func isolateConsole(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
