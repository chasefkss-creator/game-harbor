package social

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGuestProfilePin(t *testing.T) {
	dir := t.TempDir()
	id := "GameHarbor-" + guestForgePack[:16] + "-UBKZQQFQSLDK6ORSHS5VHYNDCV"
	if err := os.Mkdir(filepath.Join(dir, id), 0700); err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(dir, id, "harbor.sha512")
	for _, digest := range []string{"wrong", guestForgePack} {
		if err := os.WriteFile(receipt, []byte(digest), 0600); err != nil {
			t.Fatal(err)
		}
		if guestForgeProfile(dir, id) != (digest == guestForgePack) {
			t.Fatal("receipt verification")
		}
	}
	if guestForgeProfile(dir, "../"+id) || guestForgeProfile(dir, "Personal") {
		t.Fatal("unmanaged profile")
	}
	if guestForgeReady(dir) {
		t.Fatal("missing processed outputs")
	}
}

func TestGuestZlibVerification(t *testing.T) {
	if _, err := unpackGuestZlib([]byte("modified")); err == nil {
		t.Fatal("unverified package accepted")
	}
	dir := t.TempDir()
	if _, err := installGuestZlib(dir+":/other", nil); err == nil {
		t.Fatal("path injection")
	}
	name := filepath.Join(dir, "game-harbor-zlib-"+guestZlibDigest[:16])
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(name, "libz.so.1"), []byte("modified"), 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(name, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(name, 0700)
	if _, err := installGuestZlib(dir, nil); err == nil {
		t.Fatal("modified cached library accepted")
	}
}

func TestGuestZlibDownload(t *testing.T) {
	if os.Getenv("GAME_HARBOR_TEST_ZLIB") != "1" {
		t.Skip("opt-in Debian checksum and extraction test")
	}
	dir := t.TempDir()
	client := &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	folder, err := installGuestZlib(dir, client)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(folder, 0700)
	backup, err := installGuestZlib(dir, nil)
	if err != nil || backup != folder {
		t.Fatal("cache verification", err)
	}
}
