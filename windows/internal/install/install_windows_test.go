package install

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWritesNativeShortcut(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "Game Harbor Test.lnk")
	if err := saveLink(exe, link); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(link)
	if err != nil {
		t.Fatal(err)
	}
	if len(contents) < 76 || !bytes.Equal(contents[:4], []byte{0x4c, 0, 0, 0}) {
		t.Fatal("not a Windows shell link")
	}
}
func TestInstallAndReinstall(t *testing.T) {
	home, start := t.TempDir(), t.TempDir()
	body := []byte("MZapp fixture")
	exe, err := deploy(home, start, body)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(exe) != "Game Harbor.exe" {
		t.Fatal(exe)
	}
	raw, err := os.ReadFile(exe)
	if err != nil || !bytes.Equal(raw, body) {
		t.Fatal("app not installed")
	}
	if _, err := os.Stat(filepath.Join(start, shortcutName)); err != nil {
		t.Fatal(err)
	}
	if again, err := deploy(home, start, body); err != nil || again != exe {
		t.Fatal("repair failed", err)
	}
	if err := os.WriteFile(exe, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := deploy(home, start, body); err != nil {
		t.Fatal(err)
	}
	if repaired, err := os.ReadFile(exe); err != nil || !bytes.Equal(repaired, body) {
		t.Fatal("repair did not restore the verified app")
	}
	if _, err := deploy(home, start, nil); err == nil {
		t.Fatal("accepted empty installer")
	}
}
