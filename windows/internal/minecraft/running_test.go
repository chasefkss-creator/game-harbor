package minecraft

import (
	"context"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestApproveOnPlayerListWorld(t *testing.T) {
	dir := t.TempDir()
	h := New()
	h.prepare = func(context.Context, string, Pack) error { return nil }
	h.checkPort = func(netip.Addr, int) error { return nil }
	h.command = func(string, ...string) *exec.Cmd {
		command := exec.Command(os.Args[0], "-test.run=^TestMinecraftFixture$")
		command.Env = append(os.Environ(), "GH_MINECRAFT_FIXTURE=1")
		return command
	}
	opts := launchOptions(dir)
	opts.World.ID, opts.World.Pack = "0123456789abcdef", Vanilla("26.3")
	if err := h.Start(opts); err != nil {
		t.Fatal(err)
	}
	defer func() {
		h.Stop()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		h.Wait(ctx)
	}()
	eventually(t, func() bool { return h.Status().State == "running" })
	for _, player := range []string{"Alex", "Steve"} {
		if err := h.Approve(dir, opts.World, player); err != nil {
			t.Fatal(player, err)
		}
	}
}

func TestWorldHeldByLeftoverServer(t *testing.T) {
	root := t.TempDir()
	w := launchOptions(root).World
	save := filepath.Join(w.directory(root), "world")
	if err := os.MkdirAll(save, 0700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(save, "level.dat"), []byte("level"), 0600)
	lock, err := os.Create(filepath.Join(save, "session.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if err = lockFile(lock); err != nil {
		t.Fatal(err)
	}
	if _, err = BackupWorld(root, w); err == nil {
		t.Fatal("backed up a running world")
	}
	if _, err = CopyWorld(root, w, "Copy"); err == nil {
		t.Fatal("copied a running world")
	}
	lock.Close()
	if _, err = BackupWorld(root, w); err != nil {
		t.Fatal(err)
	}
}
