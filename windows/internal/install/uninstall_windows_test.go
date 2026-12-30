package install

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func holds(t *testing.T, path, body string) {
	t.Helper()
	if raw, err := os.ReadFile(path); err != nil || string(raw) != body {
		t.Fatalf("%s was changed: %q, %v", path, raw, err)
	}
}

func gone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s is still there: %v", path, err)
	}
}

func installed(t *testing.T, home, start, body string) string {
	t.Helper()
	exe, err := deploy(home, start, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func junction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("this system cannot create a junction: %v %s", err, out)
	}
}

func TestUninstallKeepsData(t *testing.T) {
	home, start := filepath.Join(t.TempDir(), "Game Harbor Host"), t.TempDir()
	keep := []string{
		filepath.Join(home, "settings.json"),
		filepath.Join(home, "world-one", "world", "level.dat"),
		filepath.Join(home, "minecraft-1.21.4", "server.properties"),
		filepath.Join(home, "Dashboard", "state"),
		filepath.Join(start, "Another Game.lnk"),
	}
	for _, path := range keep {
		put(t, path, "mine")
	}
	if Found(home) {
		t.Fatal("found an app before installation")
	}
	installed(t, home, start, "MZolder app")
	installed(t, home, start, "MZcurrent app")
	if !Found(home) {
		t.Fatal("the installed app was not found")
	}
	result, err := remove(home, start)
	if err != nil {
		t.Fatal(err)
	}
	if result.Apps != 2 || !result.Shortcut || len(result.Kept) != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
	gone(t, filepath.Join(home, "program"))
	gone(t, filepath.Join(start, shortcutName))
	for _, path := range keep {
		holds(t, path, "mine")
	}
	if Found(home) {
		t.Fatal("the app is still found after removal")
	}
	if again, err := remove(home, start); err != nil || again.Apps != 0 || again.Shortcut || len(again.Kept) != 0 {
		t.Fatalf("a second removal should do nothing: %+v, %v", again, err)
	}
	installed(t, home, start, "MZcurrent app")
	holds(t, keep[1], "mine")
}

func TestUninstallKeepsUnknownFiles(t *testing.T) {
	home, start := t.TempDir(), t.TempDir()
	exe := installed(t, home, start, "MZapp")
	root := filepath.Join(home, "program")
	changed := filepath.Join(root, strings.Repeat("a", 32), appName)
	other := filepath.Join(root, "my tools", "tool.exe")
	beside := filepath.Join(filepath.Dir(exe), "notes.txt")
	for _, path := range []string{changed, other, beside} {
		put(t, path, "mine")
	}
	result, err := remove(home, start)
	if err != nil {
		t.Fatal(err)
	}
	gone(t, exe)
	for _, path := range []string{changed, other, beside} {
		holds(t, path, "mine")
		if !slices.Contains(result.Kept, filepath.Dir(path)) {
			t.Fatalf("%s was not reported: %+v", path, result)
		}
	}
	if result.Apps != 1 || !result.Shortcut {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestUninstallKeepsUnrelatedShortcut(t *testing.T) {
	home, start := t.TempDir(), t.TempDir()
	installed(t, home, start, "MZapp")
	program := filepath.Join(t.TempDir(), appName)
	put(t, program, "another program")
	link := filepath.Join(start, shortcutName)
	if err := saveLink(program, link); err != nil {
		t.Fatal(err)
	}
	result, err := remove(home, start)
	if err != nil {
		t.Fatal(err)
	}
	if result.Apps != 1 || result.Shortcut || !slices.Contains(result.Kept, link) {
		t.Fatalf("unexpected result: %+v", result)
	}
	if _, err := os.Stat(link); err != nil {
		t.Fatal("removed a shortcut to another program", err)
	}
	holds(t, program, "another program")
}

func TestUninstallWaitsForOpenApp(t *testing.T) {
	home, start := t.TempDir(), t.TempDir()
	older := installed(t, home, start, "MZolder app")
	exe := installed(t, home, start, "MZcurrent app")
	name, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		t.Fatal(err)
	}
	// Like a running executable, this handle allows reads and denies writes.
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	result, err := remove(home, start)
	syscall.CloseHandle(handle)
	if !errors.Is(err, errOpen) || result.Apps != 0 {
		t.Fatalf("an open app was not refused: %+v, %v", result, err)
	}
	holds(t, older, "MZolder app")
	holds(t, exe, "MZcurrent app")
	if _, err := os.Stat(filepath.Join(start, shortcutName)); err != nil {
		t.Fatal("removed the shortcut while the app was open", err)
	}
	if result, err = remove(home, start); err != nil || result.Apps != 2 || !result.Shortcut {
		t.Fatalf("could not retry after closing the app: %+v, %v", result, err)
	}
}

func TestUninstallRefusesLinkedFolders(t *testing.T) {
	for _, name := range []string{"home", "program"} {
		t.Run(name, func(t *testing.T) {
			real, start := filepath.Join(t.TempDir(), "real"), t.TempDir()
			exe := installed(t, real, start, "MZapp")
			home := filepath.Join(t.TempDir(), "linked")
			if name == "home" {
				junction(t, home, real)
			} else {
				if err := os.Mkdir(home, 0700); err != nil {
					t.Fatal(err)
				}
				junction(t, filepath.Join(home, "program"), filepath.Join(real, "program"))
			}
			if result, err := remove(home, start); !errors.Is(err, errLinked) || result.Apps != 0 {
				t.Fatalf("followed a linked folder: %+v, %v", result, err)
			}
			holds(t, exe, "MZapp")
			if _, err := os.Stat(filepath.Join(start, shortcutName)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUninstallSkipsLinkedVersion(t *testing.T) {
	home, start := t.TempDir(), t.TempDir()
	outside := installed(t, t.TempDir(), t.TempDir(), "MZoutside app")
	exe := installed(t, home, start, "MZapp")
	link := filepath.Join(home, "program", filepath.Base(filepath.Dir(outside)))
	junction(t, link, filepath.Dir(outside))
	result, err := remove(home, start)
	if err != nil {
		t.Fatal(err)
	}
	gone(t, exe)
	holds(t, outside, "MZoutside app")
	if result.Apps != 1 || !slices.Contains(result.Kept, link) {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestUninstallRejectsRelativeFolders(t *testing.T) {
	if _, err := remove("Game Harbor Host", t.TempDir()); err == nil {
		t.Fatal("accepted a relative data folder")
	}
}
