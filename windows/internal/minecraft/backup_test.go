package minecraft

import (
	"context"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Real host sessions against the fixture server, which exits cleanly on stop.
func TestAutomaticBackups(t *testing.T) {
	dir := t.TempDir()
	var server *exec.Cmd
	h := New()
	h.prepare = func(context.Context, string, Pack) error { return nil }
	h.checkPort = func(netip.Addr, int) error { return nil }
	h.command = func(string, ...string) *exec.Cmd {
		server = exec.Command(os.Args[0], "-test.run=^TestMinecraftFixture$")
		server.Env = append(os.Environ(), "GH_MINECRAFT_FIXTURE=1")
		return server
	}
	w, err := Create(dir, "Kept", Vanilla("26.3"))
	if err != nil {
		t.Fatal(err)
	}
	level := filepath.Join(w.directory(dir), "world", "level.dat")
	turn := 0
	write := func() {
		t.Helper()
		turn++
		os.MkdirAll(filepath.Dir(level), 0700)
		if err := os.WriteFile(level, []byte("save "+strconv.Itoa(turn)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	session := func(crash bool) {
		t.Helper()
		opts := launchOptions(dir)
		opts.World = w
		if err := h.Start(opts); err != nil {
			t.Fatal(err)
		}
		eventually(t, func() bool { return h.Status().State == "running" })
		if !w.Interrupted(dir) {
			t.Fatal("a running world must be marked until it stops cleanly")
		}
		write() // The server saves while it runs.
		if crash {
			server.Process.Kill()
		} else if err := h.Stop(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := h.Wait(ctx); err != nil {
			t.Fatal(err)
		}
		if w.Interrupted(dir) != crash {
			t.Fatal("wrong marker after the session", crash)
		}
	}
	kinds := func() (good, start, other int) {
		t.Helper()
		all, err := Backups(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range all {
			switch b.Kind {
			case BackupGood:
				good++
			case BackupStart:
				start++
			default:
				other++
			}
		}
		return
	}
	// A new world has nothing to copy before its first start, and one good save after.
	session(false)
	if good, start, _ := kinds(); good != 1 || start != 0 {
		t.Fatal("first session", good, start)
	}
	manual, err := BackupWorld(dir, w)
	if err != nil || manual.Kind != BackupManual {
		t.Fatal(manual.Kind, err)
	}
	all, _ := Backups(dir)
	first := all[len(all)-1].ID
	if err = PinBackup(dir, first, true); err != nil {
		t.Fatal(err)
	}
	// An unchanged world is not copied again before the next start.
	session(false)
	if good, start, _ := kinds(); good != 2 || start != 0 {
		t.Fatal("second session", good, start)
	}
	// After a crash, what is on disk is kept before the next start, but never called good.
	session(true)
	if b, err := BackupWorld(dir, w); err != nil || b.Kind != BackupUnsure {
		t.Fatal(b.Kind, err)
	}
	write()
	session(true)
	if good, start, other := kinds(); good != 2 || start != 1 || other != 2 {
		t.Fatal("after crashes", good, start, other)
	}
	for range 8 {
		session(false)
	}
	good, _, other := kinds()
	if good != keepBackups+1 || other != 2 {
		t.Fatal("clean-up must keep six, the pinned one and those made by hand", good, other)
	}
	if b, _, err := loadBackup(dir, first); err != nil || !b.Pinned {
		t.Fatal("pinned save was removed", err)
	}
	if err = PinBackup(dir, first, false); err != nil {
		t.Fatal(err)
	}
	session(false)
	if good, _, _ = kinds(); good != keepBackups {
		t.Fatal("an unpinned save returns to normal clean-up", good)
	}
	// A crash while stopping exits 0, but it must not count as a good save.
	before, _ := Backups(dir)
	t.Setenv("GH_MINECRAFT_CRASH", "1")
	opts := launchOptions(dir)
	opts.World = w
	if err = h.Start(opts); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return h.Status().State == "running" })
	write()
	h.Stop()
	eventually(t, func() bool { return h.Status().State == "failed" })
	if after, _ := Backups(dir); len(after) != len(before) || !w.Interrupted(dir) {
		t.Fatal("a crash while stopping was treated as a clean stop")
	}
	entries, _ := os.ReadDir(backupRoot(dir))
	for _, entry := range entries {
		if entry.Name()[0] == '.' {
			t.Fatal("left a partial copy behind", entry.Name())
		}
	}
}

func TestBackupPromotedAfterCleanStop(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "Same", Vanilla("26.3"))
	if err != nil {
		t.Fatal(err)
	}
	save := filepath.Join(w.directory(dir), "world")
	os.MkdirAll(save, 0700)
	os.WriteFile(filepath.Join(save, "level.dat"), []byte("one"), 0600)
	for _, kind := range []string{BackupStart, BackupStart, BackupGood, BackupStart} {
		if err = autoBackup(dir, w, kind); err != nil {
			t.Fatal(err)
		}
	}
	all, err := Backups(dir)
	if err != nil || len(all) != 1 || all[0].Kind != BackupGood {
		t.Fatal(all, err)
	}
	// One made by hand after a crash keeps its kind, so clean-up never applies to it.
	os.WriteFile(filepath.Join(save, "level.dat"), []byte("two!"), 0600)
	os.WriteFile(filepath.Join(w.directory(dir), openMarker), nil, 0600)
	if _, err = BackupWorld(dir, w); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(w.directory(dir), openMarker))
	if err = autoBackup(dir, w, BackupGood); err != nil {
		t.Fatal(err)
	}
	if all, _ = Backups(dir); len(all) != 3 || all[0].Kind != BackupGood || all[1].Kind != BackupUnsure {
		t.Fatal(all)
	}
	for range MaxPinned {
		b, err := BackupWorld(dir, w)
		if err != nil || PinBackup(dir, b.ID, true) != nil {
			t.Fatal(err)
		}
	}
	if PinBackup(dir, all[0].ID, true) == nil {
		t.Fatal("pinned more than the limit")
	}
}
