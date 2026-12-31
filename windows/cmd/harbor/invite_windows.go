package main

import (
	"errors"
	"gameharbor/windows/internal/social"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const copyDataMessage = 0x4a // WM_COPYDATA
const inviteTag = 0x47484931

var inviteProperty = syscall.StringToUTF16Ptr("GameHarbor.Invitation.1")

type inviteData struct {
	tag  uintptr
	size uint32
	data uintptr
}

// A protocol association necessarily receives the URL in argv. A cold start
// passes it to the long-lived process over an anonymous pipe instead.
func launchInvite(uri string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	_, err = io.WriteString(writer, uri) // bounded to 160 bytes
	writer.Close()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "--invite-stdin")
	cmd.Stdin = reader
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func invitationArgs(args []string, stdin io.Reader) (string, error) {
	if len(args) == 0 {
		return "", nil
	}
	var uri string
	if len(args) == 1 && args[0] == "--invite-stdin" {
		if b, err := io.ReadAll(io.LimitReader(stdin, 161)); err == nil {
			uri = string(b)
		}
	} else if len(args) == 2 && args[0] == "--review-invite" {
		uri = args[1]
	}
	if social.DesktopInvite(uri) == "" {
		return "", errors.New("Invalid invitation. Copy the full private link and choose Join game → Paste invite link.")
	}
	return uri, nil
}

// Only send to the dashboard of this exact executable in this login session.
// A window title or a window property alone is not proof of identity.
func inviteWindow(hwnd uintptr, exe string) bool {
	if found, _, _ := prismUser.NewProc("GetPropW").Call(hwnd, uintptr(unsafe.Pointer(inviteProperty))); found != inviteTag {
		return false
	}
	var pid uint32
	prismUser.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	if !prismOwnProcess(process, pid) {
		return false
	}
	image := make([]uint16, 32768)
	size := uint32(len(image))
	ok, _, _ := prismKernel.NewProc("QueryFullProcessImageNameW").Call(uintptr(process), 0, uintptr(unsafe.Pointer(&image[0])), uintptr(unsafe.Pointer(&size)))
	return ok != 0 && strings.EqualFold(windows.UTF16ToString(image[:size]), exe)
}

func forwardInvitation(uri string) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	sent := false
	callback := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if !inviteWindow(hwnd, exe) {
			return 1
		}
		bytes := []byte(uri)
		packet := inviteData{inviteTag, uint32(len(bytes)), uintptr(unsafe.Pointer(&bytes[0]))}
		var result uintptr
		ok, _, _ := prismUser.NewProc("SendMessageTimeoutW").Call(hwnd, copyDataMessage, 0, uintptr(unsafe.Pointer(&packet)), 2, 2500, uintptr(unsafe.Pointer(&result)))
		runtime.KeepAlive(bytes)
		if ok != 0 && result == 1 {
			prismUser.NewProc("ShowWindowAsync").Call(hwnd, 9) // SW_RESTORE
			prismUser.NewProc("SetForegroundWindow").Call(hwnd)
			sent = true
			return 0
		}
		return 1
	})
	prismUser.NewProc("EnumWindows").Call(callback, 0)
	return sent
}

// Copy bounded, untrusted data while the OS still owns the message buffer.
// ReadProcessMemory avoids dereferencing an invalid pointer in the UI thread.
func receivedInvitation(lp uintptr) string {
	read := func(src uintptr, dst unsafe.Pointer, n uintptr) bool {
		ok, _, _ := prismKernel.NewProc("ReadProcessMemory").Call(uintptr(windows.CurrentProcess()), src, uintptr(dst), n, 0)
		return ok != 0
	}
	var packet inviteData
	var b [160]byte
	if !read(lp, unsafe.Pointer(&packet), unsafe.Sizeof(packet)) || packet.tag != inviteTag || packet.size > uint32(len(b)) || packet.size == 0 || !read(packet.data, unsafe.Pointer(&b[0]), uintptr(packet.size)) {
		return ""
	}
	return social.DesktopInvite(string(b[:packet.size]))
}
