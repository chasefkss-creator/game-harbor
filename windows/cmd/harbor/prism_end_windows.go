package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Matching a path in the classpath is enough to lock a profile for edits.
// Ending a game requires Prism's Java entry point and one exact natives path.
// Do not accept a server, a different main class, or appended arguments.
func prismClientCommand(command, dir, profile, program string) bool {
	if !validPrismID(profile) || (program != "java.exe" && program != "javaw.exe") {
		return false
	}
	cmd, err := windows.UTF16PtrFromString(command)
	if err != nil {
		return false
	}
	var count int32
	args, err := windows.CommandLineToArgv(cmd, &count)
	if err != nil {
		return false
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(args)))
	if count < 5 || count > int32(len(args)) {
		return false
	}
	arg := func(i int32) string { return windows.UTF16PtrToString(&args[i][0]) }
	if !strings.EqualFold(filepath.Base(arg(0)), program) || arg(count-1) != "org.prismlauncher.EntryPoint" {
		return false
	}
	natives, classpath := false, false
	for i := int32(1); i < count-1; i++ {
		option := arg(i)
		switch option {
		case "-cp", "-classpath", "--class-path":
			i++
			if classpath || i >= count-1 || arg(i) == "" {
				return false
			}
			classpath = true
		case "-jar", "-m", "--module", "--":
			return false
		default:
			if !strings.HasPrefix(option, "-") {
				return false
			}
			if path, ok := strings.CutPrefix(option, "-Djava.library.path="); ok {
				if natives || !strings.EqualFold(filepath.FromSlash(path), filepath.Join(dir, profile, "natives")) {
					return false
				}
				natives = true
			}
		}
	}
	return natives && classpath
}

var prismConfirmEnd = func(a *app, game prismGame) bool {
	// Yes / No, warning icon, default No. Use the server-side record, never
	// the profile or PID supplied by a web page.
	return a.window != nil && a.window.Message("Force quit Minecraft?",
		fmt.Sprintf("Force quit %s?\n\nThis can lose unsaved progress or damage a world. If the server still lists you, disconnect there first. Only continue if you closed this game and are sure it has finished saving.", game.String()), 0x134) == 6
}

func prismOwnProcess(process windows.Handle, pid uint32) bool {
	var own, other uint32
	if windows.ProcessIdToSessionId(uint32(os.Getpid()), &own) != nil ||
		windows.ProcessIdToSessionId(pid, &other) != nil || own != other {
		return false
	}
	mine, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer mine.Close()
	var token windows.Token
	if windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	user, err := mine.GetTokenUser()
	if err != nil {
		return false
	}
	owner, err := token.GetTokenUser()
	return err == nil && owner.User.Sid.Equals(user.User.Sid)
}

// Never reopen by PID to end the process. Check the actual executable, owner,
// command line, windows, creation time and write counter on the pinned target.
func endPrismGame(dir string, game prismGame) error {
	if err := game.blocked(); err != nil {
		return err
	}
	unverified := errors.New("Couldn’t verify the same hidden Minecraft client. Nothing was ended. Find the stuck game again.")
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, game.pid)
	if err != nil {
		return unverified
	}
	defer windows.CloseHandle(process)
	if !prismOwnProcess(process, game.pid) {
		return unverified
	}
	image := make([]uint16, 32768)
	size := uint32(len(image))
	ok, _, _ := prismKernel.NewProc("QueryFullProcessImageNameW").Call(uintptr(process), 0, uintptr(unsafe.Pointer(&image[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || !strings.EqualFold(filepath.Base(windows.UTF16ToString(image[:size])), game.program) {
		return unverified
	}
	command, running, err := prismHandleCommand(process)
	if err != nil || !running || !prismClientCommand(command, dir, game.profile, game.program) {
		return unverified
	}
	if visible := prismVisibleWindows(); visible == nil || visible[game.pid] {
		return unverified
	}
	created, writes, counted := prismHandleActivity(process)
	if !counted || created != game.created {
		return unverified
	}
	if writes != game.writes {
		return errPrismWriting
	}
	if windows.TerminateProcess(process, 1) != nil {
		return errors.New("Windows couldn’t end that game. Find the stuck game again to check its status.")
	}
	if status, err := windows.WaitForSingleObject(process, 2000); err != nil || status != windows.WAIT_OBJECT_0 {
		return errors.New("Windows hasn’t confirmed the game closed. Wait a minute and check again.")
	}
	return nil
}
