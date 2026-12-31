package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const appName = "Game Harbor.exe"

var (
	errLinked = errors.New("The Game Harbor app folder is a link or is not a regular folder. Setup did not remove anything.")
	errOpen   = errors.New("Game Harbor is still open. Save and stop your servers, close Game Harbor and try again.")
)

// Removal reports what Uninstall removed and anything it chose to leave.
type Removal struct {
	Apps     int
	Shortcut bool
	Kept     []string
}

// Found reports whether this account has an installed copy to manage. It only
// checks names, so Uninstall still has to verify each app before removing it.
func Found(home string) bool {
	entries, _ := os.ReadDir(filepath.Join(home, "program"))
	for _, entry := range entries {
		if versionName(entry.Name()) {
			return true
		}
	}
	return false
}

// Uninstall removes verified app files and their Start menu shortcut. Worlds,
// settings and everything else outside the program folder are never touched.
func Uninstall(home string) (Removal, error) {
	start, err := programs()
	if err != nil {
		return Removal{}, err
	}
	result, err := remove(home, start)
	if err == nil {
		unregisterProtocol(protocolPath, home)
	}
	return result, err
}

// remove only deletes named files and empty folders. Never make it recursive:
// a file that Setup did not write must survive, even inside the program folder.
func remove(home, start string) (Removal, error) {
	var result Removal
	if !filepath.IsAbs(home) || !filepath.IsAbs(start) {
		return result, errors.New("Windows could not locate the Game Harbor folders.")
	}
	root := filepath.Join(home, "program")
	for _, dir := range []string{home, root} {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return result, err
		}
		if linked(info) || !info.IsDir() {
			return result, errLinked
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	var apps []string
	for _, entry := range entries {
		dir := filepath.Join(root, entry.Name())
		ok, err := verified(dir)
		if err != nil {
			return result, openError(err)
		}
		if !ok {
			result.Kept = append(result.Kept, dir)
			continue
		}
		apps = append(apps, filepath.Join(dir, appName))
	}
	shortcut := filepath.Join(start, shortcutName)
	target := ownedTarget(shortcut, apps)
	// Remove the shortcut target last. If an earlier removal fails, the
	// shortcut still works and a retry can verify ownership again.
	for i, app := range apps {
		if app == target {
			apps[i], apps[len(apps)-1] = apps[len(apps)-1], app
			break
		}
	}

	// Windows denies write access to a running executable. Check every version
	// before the first removal so an open app leaves the installation intact.
	for _, app := range apps {
		file, err := os.OpenFile(app, os.O_RDWR, 0)
		if err != nil {
			return result, openError(err)
		}
		file.Close()
	}
	for _, app := range apps {
		if err := os.Remove(app); err != nil {
			return result, openError(err)
		}
		result.Apps++
		if err := os.Remove(filepath.Dir(app)); err != nil {
			result.Kept = append(result.Kept, filepath.Dir(app))
		}
	}
	// Fails harmlessly when anything was left inside.
	os.Remove(root)

	if _, err := os.Lstat(shortcut); err == nil {
		if target != "" {
			if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
				result.Shortcut = os.Remove(shortcut) == nil
			}
		}
		if !result.Shortcut {
			result.Kept = append(result.Kept, shortcut)
		}
	}
	return result, nil
}

func openError(err error) error {
	const sharingViolation = syscall.Errno(32)
	if errors.Is(err, sharingViolation) {
		return errOpen
	}
	return fmt.Errorf("Windows could not remove the Game Harbor app. Your worlds and settings were not changed.\n\n%w", err)
}

// linked also covers junctions, which Go does not report as symbolic links.
func linked(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func versionName(name string) bool {
	return len(name) == 32 && strings.Trim(name, "0123456789abcdef") == ""
}

// verified matches the app with the checksum in its folder name, as written by
// deploy. Links, damaged apps and unrelated files don't qualify.
func verified(dir string) (bool, error) {
	if !versionName(filepath.Base(dir)) {
		return false, nil
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return false, err
	}
	if linked(info) || !info.IsDir() {
		return false, nil
	}
	app := filepath.Join(dir, appName)
	info, err = os.Lstat(app)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if linked(info) || !info.Mode().IsRegular() {
		return false, nil
	}
	check, err := checksum(app)
	if err != nil {
		return false, err
	}
	return check[:32] == filepath.Base(dir), nil
}

// ownedTarget returns the shortcut's target if it opens an app in root. A
// shortcut with the same name that opens another program returns "".
func ownedTarget(shortcut string, apps []string) string {
	info, err := os.Lstat(shortcut)
	if err != nil || linked(info) || !info.Mode().IsRegular() {
		return ""
	}
	target, err := readLink(shortcut)
	if err != nil || !filepath.IsAbs(target) {
		return ""
	}
	target = filepath.Clean(target)
	// Never probe a shortcut's destination. It may point at a remote share.
	// Keep uncertain shortcuts, including aliases, rather than resolving them.
	for _, app := range apps {
		if strings.EqualFold(target, filepath.Clean(app)) {
			return app
		}
	}
	return ""
}

// readLink reads a shortcut's stored target without resolving or opening it.
func readLink(path string) (string, error) {
	filename, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := initialize.Call(0, 2) // apartment-threaded
	if int32(hr) < 0 {
		return "", syscall.Errno(hr)
	}
	defer uninitialize.Call()
	type object struct{ table *[21]uintptr }
	var link, loader *object
	hr, _, _ = createInstance.Call(uintptr(unsafe.Pointer(&shellClass)), 0, 1,
		uintptr(unsafe.Pointer(&shellLink)), uintptr(unsafe.Pointer(&link)))
	if int32(hr) < 0 {
		return "", syscall.Errno(hr)
	}
	defer syscall.SyscallN(link.table[2], uintptr(unsafe.Pointer(link)))
	hr, _, _ = syscall.SyscallN(link.table[0], uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&persistFile)), uintptr(unsafe.Pointer(&loader)))
	if int32(hr) < 0 {
		return "", syscall.Errno(hr)
	}
	defer syscall.SyscallN(loader.table[2], uintptr(unsafe.Pointer(loader)))
	// IPersistFile::Load, read-only.
	hr, _, _ = syscall.SyscallN(loader.table[5], uintptr(unsafe.Pointer(loader)), uintptr(unsafe.Pointer(filename)), 0)
	runtime.KeepAlive(filename)
	if int32(hr) < 0 {
		return "", syscall.Errno(hr)
	}
	// IShellLinkW::GetPath
	var target [1024]uint16
	hr, _, _ = syscall.SyscallN(link.table[3], uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&target[0])), uintptr(len(target)), 0, 4) // SLGP_RAWPATH
	if int32(hr) < 0 {
		return "", syscall.Errno(hr)
	}
	return syscall.UTF16ToString(target[:]), nil
}
