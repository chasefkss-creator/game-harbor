package install

import (
	"bytes"
	"crypto/sha256"
	"fmt"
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

func TestReleasePayloadCleanInstall(t *testing.T) {
	source := os.Getenv("GH_SETUP_PAYLOAD")
	digest := os.Getenv("GH_SETUP_SHA256")
	if source == "" || digest == "" {
		t.Skip("set GH_SETUP_PAYLOAD and GH_SETUP_SHA256 to test a private installer payload")
	}
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(body)) != digest {
		t.Fatal("the release payload checksum does not match")
	}
	home, programs := t.TempDir(), t.TempDir()
	exe, err := deploy(home, programs, body)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := checksum(exe)
	if err != nil || actual != digest {
		t.Fatal("the installed application checksum does not match", err)
	}
	if info, err := os.Stat(filepath.Join(programs, shortcutName)); err != nil || info.Size() == 0 {
		t.Fatal("the Start menu shortcut was not created", err)
	}
	t.Log("Verified a clean install of the release payload and its Windows shortcut in fresh directories.")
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
