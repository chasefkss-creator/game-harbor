package desktop

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Someone who only follows an invite link may have no home network to trust.
// This drives the real Win32 page, once per process because of its window class.
func TestInstallerCanSkipHomeNetwork(t *testing.T) {
	const click = 0xf5 // BM_CLICK
	home := filepath.Join(t.TempDir(), "Game Harbor Host")
	opened, done, cancelled := false, false, false
	Run("Game Harbor network test", func(w *Window) {
		opened = true
		find := func(text string) uintptr {
			for h := range w.buttons {
				if Read(h) == text {
					return h
				}
			}
			return 0
		}
		enabled := func(h uintptr) bool {
			on, _, _ := user.NewProc("IsWindowEnabled").Call(h)
			return on != 0
		}
		stop := func() { cancelled = true; w.Close() }

		// The dashboard's own network settings offer nothing to skip.
		w.Network(home, false, stop, stop)
		if find("Skip for now") != 0 || find("Save network") == 0 {
			t.Error("unexpected buttons in network settings")
		}

		w.Network(home, true, func() { done = true; w.Close() }, stop)
		skip, install := find("Skip for now"), find("Install Game Harbor")
		if skip == 0 || !enabled(skip) {
			t.Error("setup cannot continue without a home network")
			w.Close()
			return
		}
		if install == 0 || enabled(install) {
			t.Error("setup accepted a network that was never trusted")
		}
		w.Tick = func() { // Runs once the message loop has started.
			w.Tick = func() { t.Error("the page did not close"); w.Close() }
			time.AfterFunc(0, func() { post.Call(skip, click, 0, 0) })
		}
	})
	if !opened {
		t.Skip("Windows could not open a window in this session")
	}
	if !done || cancelled {
		t.Fatal("skipping did not continue the installation", done, cancelled)
	}
	if _, err := os.Stat(filepath.Join(home, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("skipping saved a network choice", err)
	}
}
