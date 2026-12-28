package minecraft

import (
	"os/exec"
	"syscall"
)

func isolateConsole(command *exec.Cmd) {
	// Keep Java in its own process group without a console window.
	const createNewProcessGroup = 0x200
	const createNoWindow = 0x08000000
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow | createNewProcessGroup, HideWindow: true}
}
