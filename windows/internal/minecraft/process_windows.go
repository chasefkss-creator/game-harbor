package minecraft

import (
	"os/exec"
	"syscall"
)

func isolateConsole(command *exec.Cmd) {
	// Keep Ctrl+C in the wizard from bypassing Java's save-and-stop command.
	const createNewProcessGroup = 0x200
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup, HideWindow: true}
}
