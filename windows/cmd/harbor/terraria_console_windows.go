package main

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

// Only two fixed commands go to our own private child console. The Windows
// server ignores redirected stdin when reading interactive commands.
func terraCommand(pid int, cmd string) error {
	if pid <= 0 || (cmd != "save" && cmd != "exit") {
		return errInvalid
	}
	consoleMu.Lock()
	defer consoleMu.Unlock()
	k := windows.NewLazySystemDLL("kernel32.dll")
	if ok, _, e := k.NewProc("AttachConsole").Call(uintptr(pid)); ok == 0 {
		return e
	}
	defer k.NewProc("FreeConsole").Call()
	name, _ := windows.UTF16PtrFromString("CONIN$")
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	type event struct {
		Kind, Padding           uint16
		Down                    uint32
		Repeat, Key, Scan, Char uint16
		Flags                   uint32
	}
	var keys []event
	for _, c := range cmd + "\r" {
		key := uint16(c)
		if c != '\r' {
			key -= 32
		}
		scan, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("MapVirtualKeyW").Call(uintptr(key), 0)
		down := event{Kind: 1, Down: 1, Repeat: 1, Key: key, Scan: uint16(scan), Char: uint16(c)}
		up := down
		up.Down = 0
		keys = append(keys, down, up)
	}
	var written uint32
	ok, _, _ := k.NewProc("WriteConsoleInputW").Call(uintptr(h), uintptr(unsafe.Pointer(&keys[0])), uintptr(len(keys)), uintptr(unsafe.Pointer(&written)))
	if ok == 0 || int(written) != len(keys) {
		return errors.New("Could not send the Terraria command.")
	}
	return nil
}

// Terraria on Windows requires a real console for input even when hidden.
// Give only the world lock to the child, before it begins running.
func terraStart(cmd *exec.Cmd, lock *os.File) (*os.Process, error) {
	exe, e := windows.UTF16PtrFromString(cmd.Path)
	if e != nil {
		return nil, e
	}
	args := make([]string, len(cmd.Args))
	for i, arg := range cmd.Args {
		args[i] = syscall.EscapeArg(arg)
	}
	argv, e := windows.UTF16PtrFromString(strings.Join(args, " "))
	if e != nil {
		return nil, e
	}
	cwd, e := windows.UTF16PtrFromString(cmd.Dir)
	if e != nil {
		return nil, e
	}
	var info windows.ProcessInformation
	var startup windows.StartupInfo
	startup.Cb = uint32(unsafe.Sizeof(startup))
	startup.Flags = windows.STARTF_USESHOWWINDOW
	startup.ShowWindow = windows.SW_HIDE
	if e = windows.CreateProcess(exe, argv, nil, nil, false, windows.CREATE_NEW_CONSOLE|windows.CREATE_SUSPENDED, nil, cwd, &startup, &info); e != nil {
		return nil, e
	}
	defer windows.CloseHandle(info.Thread)
	defer windows.CloseHandle(info.Process)
	var remote windows.Handle
	e = windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(lock.Fd()), info.Process, &remote, 0, false, windows.DUPLICATE_SAME_ACCESS)
	if e != nil {
		windows.TerminateProcess(info.Process, 1)
		return nil, e
	}
	process, e := os.FindProcess(int(info.ProcessId))
	if e != nil {
		windows.TerminateProcess(info.Process, 1)
		return nil, e
	}
	if _, e = windows.ResumeThread(info.Thread); e != nil {
		windows.TerminateProcess(info.Process, 1)
		process.Release()
		return nil, e
	}
	return process, nil
}
