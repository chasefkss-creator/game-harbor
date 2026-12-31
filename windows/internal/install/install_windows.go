// Package install handles the Windows per-user executable and Start menu link.
package install

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	shell = syscall.NewLazyDLL("shell32.dll")
	ole   = syscall.NewLazyDLL("ole32.dll")

	getKnownFolder = shell.NewProc("SHGetKnownFolderPath")
	freeMemory     = ole.NewProc("CoTaskMemFree")
	initialize     = ole.NewProc("CoInitializeEx")
	uninitialize   = ole.NewProc("CoUninitialize")
	createInstance = ole.NewProc("CoCreateInstance")
)

const shortcutName = "Game Harbor.lnk"

type guid struct {
	a    uint32
	b, c uint16
	d    [8]byte
}

var (
	folderPrograms = guid{0xa77f5d77, 0x2e2b, 0x44c3, [8]byte{0xa6, 0xa2, 0xab, 0xa6, 0x01, 0x05, 0x4a, 0x51}}
	shellClass     = guid{0x00021401, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	shellLink      = guid{0x000214f9, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	persistFile    = guid{0x0000010b, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

func programs() (string, error) {
	var path *uint16
	const allowCreate = 0x8000
	result, _, _ := getKnownFolder.Call(uintptr(unsafe.Pointer(&folderPrograms)), allowCreate, 0, uintptr(unsafe.Pointer(&path)))
	if int32(result) < 0 {
		return "", syscall.Errno(result)
	}
	if path == nil {
		return "", errors.New("Start menu Programs folder unavailable")
	}
	defer freeMemory.Call(uintptr(unsafe.Pointer(path)))
	length := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(path), length*2)) != 0 {
		length++
	}
	return syscall.UTF16ToString(unsafe.Slice(path, length)), nil
}

func installationPath(home, check string) string {
	return filepath.Join(home, "program", check[:32], "Game Harbor.exe")
}

func checksum(path string) (string, error) {
	in, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer in.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, in); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// Run installs the embedded desktop app, never the installer itself.
func Run(home string, payload []byte) (string, error) {
	start, err := programs()
	if err != nil {
		return "", err
	}
	target, err := deploy(home, start, payload)
	if err != nil {
		return "", err
	}
	return target, registerProtocol(protocolPath, home, target)
}

func deploy(home, start string, payload []byte) (string, error) {
	if len(payload) < 2 || !bytes.Equal(payload[:2], []byte("MZ")) {
		return "", errors.New("Game Harbor is missing from this installer. Download the complete installer again.")
	}
	check := sha256.Sum256(payload)
	digest := hex.EncodeToString(check[:])
	target := installationPath(home, digest)
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(target)
	repair := errors.Is(err, os.ErrNotExist)
	if err == nil && info.Mode().IsRegular() {
		actual, readErr := checksum(target)
		if readErr != nil {
			return "", readErr
		}
		repair = actual != digest
	}
	if repair {
		temp, err := os.CreateTemp(dir, ".install-*.exe")
		if err != nil {
			return "", err
		}
		name := temp.Name()
		defer os.Remove(name)
		_, err = temp.Write(payload)
		if err == nil {
			err = temp.Sync()
		}
		closeErr := temp.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
		if actual, err := checksum(name); err != nil || actual != digest {
			return "", errors.New("Game Harbor could not verify the installed app.")
		}
		if err := os.Rename(name, target); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	info, err = os.Lstat(target)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("The app file is unavailable.")
	}
	if actual, err := checksum(target); err != nil || actual != digest {
		return "", errors.New("The existing app does not match this installer.")
	}
	temp, err := os.MkdirTemp(start, ".game-harbor-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp)
	link := filepath.Join(temp, shortcutName)
	defer os.Remove(link)
	if err := saveLink(target, link); err != nil {
		return "", err
	}
	if err := os.Rename(link, filepath.Join(start, shortcutName)); err != nil {
		return "", err
	}
	return target, nil
}

func saveLink(executable, path string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := initialize.Call(0, 2) // apartment-threaded
	if int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	defer uninitialize.Call()
	// IShellLinkW and IPersistFile use ordinary COM vtables.
	type object struct{ table *[21]uintptr }
	var link, saver *object
	hr, _, _ = createInstance.Call(uintptr(unsafe.Pointer(&shellClass)), 0, 1,
		uintptr(unsafe.Pointer(&shellLink)), uintptr(unsafe.Pointer(&link)))
	if int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	defer syscall.SyscallN(link.table[2], uintptr(unsafe.Pointer(link)))
	target, err := syscall.UTF16PtrFromString(executable)
	if err != nil {
		return err
	}
	hr, _, _ = syscall.SyscallN(link.table[20], uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(target)))
	runtime.KeepAlive(target)
	if int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	hr, _, _ = syscall.SyscallN(link.table[0], uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&persistFile)), uintptr(unsafe.Pointer(&saver)))
	if int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	defer syscall.SyscallN(saver.table[2], uintptr(unsafe.Pointer(saver)))
	filename, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	hr, _, _ = syscall.SyscallN(saver.table[6], uintptr(unsafe.Pointer(saver)), uintptr(unsafe.Pointer(filename)), 1)
	runtime.KeepAlive(filename)
	if int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	return nil
}
