package main

import (
	"context"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPrismWorldBackupRestore(t *testing.T) {
	f := newPrismFixture(t)
	if err := os.MkdirAll(f.app.home, 0700); err != nil {
		t.Fatal(err)
	}
	world := filepath.Join(f.instance, "minecraft", "saves", "Mine")
	level := filepath.Join(world, "level.dat")
	putPrism(t, level, []byte("original"))
	putPrism(t, filepath.Join(world, "session.lock"), []byte("lock"))
	putPrism(t, filepath.Join(world, "region", "r.0.0.mca"), []byte("region"))
	revision, _ := f.inspect(t)
	started := false
	prismStart = func(string) (func() error, error) { started = true; return nil, nil }
	_, err := f.run(t, "launch", prismRequest{Instance: "Friends", Revision: revision, Confirm: true})
	if err != nil || !started {
		t.Fatalf("launch failed: %v", err)
	}
	worlds, err := f.app.savedWorlds("prism")
	if err != nil || len(worlds) != 1 || len(worlds[0].Copies) != 1 || worlds[0].Copies[0].Kind != "start" {
		t.Fatalf("expected one copy: %#v, %v", worlds, err)
	}
	w, c := worlds[0], worlds[0].Copies[0]
	if _, err := os.Stat(filepath.Join(c.path, "session.lock")); !os.IsNotExist(err) {
		t.Fatalf("copied Minecraft's lock: %v", err)
	}
	putPrism(t, level, []byte("changed"))
	if _, err := f.app.restoreCopyWithContext(context.Background(), w, c, "Restored"); err != nil {
		t.Fatal(err)
	}
	disk := t.TempDir()
	d := drive{root: disk, Label: "Test disk", Free: 1 << 30}
	if err := f.app.exportCopy(context.Background(), w, c, d, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	exports, err := os.ReadDir(filepath.Join(disk, driveFolder))
	if err != nil || len(exports) != 1 {
		t.Fatalf("missing drive copy: %v %v", exports, err)
	}
	exported := filepath.Join(disk, driveFolder, exports[0].Name())
	record, err := readDriveCopy(exported)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.app.importCopy(context.Background(), exported, record, "From disk", func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if bytes, err := os.ReadFile(filepath.Join(filepath.Dir(world), "From disk", "level.dat")); err != nil || string(bytes) != "original" {
		t.Fatalf("drive copy = %q (%v)", bytes, err)
	}
	if _, err := f.app.restoreCopyWithContext(context.Background(), w, c, "restored"); err == nil {
		t.Fatal("accepted an existing world name")
	}
	for path, want := range map[string]string{level: "changed", filepath.Join(filepath.Dir(world), "Restored", "level.dat"): "original"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("level data = %q (%v), want %q", data, err, want)
		}
	}
}

func TestPrismCrashDate(t *testing.T) {
	f := newPrismFixture(t)
	launch := time.Now().Add(-time.Hour).UnixMilli()
	putPrism(t, filepath.Join(f.instance, "instance.cfg"), []byte("[General]\nlastLaunchTime="+strconv.FormatInt(launch, 10)+"\n"))
	report := filepath.Join(f.instance, "minecraft", "crash-reports", "crash-2026-12-29_10.30.00-client.txt")
	putPrism(t, report, []byte("private contents"))
	at := time.UnixMilli(launch + 1000)
	if err := os.Chtimes(report, at, at); err != nil {
		t.Fatal(err)
	}
	inspect, err := f.run(t, "inspect", prismRequest{Instance: "Friends"})
	if err != nil || inspect["crashAt"] != float64(at.UnixMilli()) {
		t.Fatalf("wrong crash date: %v %v", inspect["crashAt"], err)
	}
	putPrism(t, filepath.Join(f.instance, "instance.cfg"), []byte("[General]\nlastLaunchTime="+strconv.FormatInt(launch+2000, 10)+"\n"))
	inspect, err = f.run(t, "inspect", prismRequest{Instance: "Friends"})
	if err != nil || inspect["crashAt"] != float64(0) {
		t.Fatalf("old crash was not cleared: %v %v", inspect["crashAt"], err)
	}
}

func TestPrismAfterPlayAndRetention(t *testing.T) {
	f := newPrismFixture(t)
	if err := os.MkdirAll(f.app.home, 0700); err != nil {
		t.Fatal(err)
	}
	oldBusy := prismGameBusy
	prismGameBusy = func(string) error { return nil }
	t.Cleanup(func() { prismGameBusy = oldBusy })
	dir, root, instance, err := openPrismInstance("Friends")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	defer instance.Close()
	world := filepath.Join(f.instance, "minecraft", "saves", "Mine")
	level := filepath.Join(world, "level.dat")
	putPrism(t, level, []byte("first"))
	_, baseline, err := prismLiveWorlds(instance, true)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() {
		t.Helper()
		if err := prismWorldSnapshot(context.Background(), f.app.home, "Friends", world, "start", func() error { return prismBusy(dir) }); err != nil {
			t.Fatal(err)
		}
	}
	snapshot()
	snapshot()
	found, err := f.app.savedWorlds("prism")
	if err != nil || len(found) != 1 || len(found[0].Copies) != 1 {
		t.Fatalf("unchanged world was copied twice: %v %v", found, err)
	}
	first := found[0].Copies[0].path
	for n := range 5 {
		putPrism(t, level, make([]byte, 30+n))
		snapshot()
	}
	found, err = f.app.savedWorlds("prism")
	if err != nil || len(found) != 1 || len(found[0].Copies) != 4 {
		t.Fatalf("expected four starting copies: %v %v", found, err)
	}
	if data, err := os.ReadFile(filepath.Join(first, "level.dat")); err != nil || string(data) != "first" {
		t.Fatalf("first copy disappeared: %q %v", data, err)
	}
	launch := time.Now().Add(-time.Minute).UnixMilli()
	putPrism(t, filepath.Join(f.instance, "instance.cfg"), []byte("[General]\nlastLaunchTime="+strconv.FormatInt(launch, 10)+"\ntotalTimePlayed=30\n"))
	if done, err := snapshotPrismAfterPlay(f.app.home, "Friends", prismProfile{}, baseline); !done || err != nil {
		t.Fatalf("after play: %v %v", done, err)
	}
	found, err = f.app.savedWorlds("prism")
	if err != nil || len(found) != 1 || len(found[0].Copies) != 5 || found[0].Copies[0].Kind != "after" {
		t.Fatalf("expected after-play copy: %v %v", found, err)
	}
}

func TestPartialPrismBackup(t *testing.T) {
	f := newPrismFixture(t)
	if err := os.MkdirAll(f.app.home, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Broken", "Healthy"} {
		data := []byte("world")
		if name == "Broken" {
			data = nil
		}
		putPrism(t, filepath.Join(f.instance, "minecraft", "saves", name, "level.dat"), data)
	}
	rev, _ := f.inspect(t)
	started := false
	prismStart = func(string) (func() error, error) { started = true; return nil, nil }
	_, err := f.run(t, "launch", prismRequest{Instance: "Friends", Revision: rev, Confirm: true})
	if err == nil || !strings.Contains(err.Error(), "Broken") || started {
		t.Fatalf("expected warning before launch, got %v", err)
	}
	copies, err := filepath.Glob(filepath.Join(prismWorldBase(f.app.home), "Friends", "Healthy", "start-*", "level.dat"))
	if err != nil || len(copies) != 1 {
		t.Fatalf("healthy save skipped: %v %v", copies, err)
	}
}
func TestPrismWorldTransientLock(t *testing.T) {
	src, parent := t.TempDir(), t.TempDir()
	putPrism(t, filepath.Join(src, "level.dat"), []byte("original"))
	checks := 0
	guard := func() error {
		checks++
		if checks == 1 {
			paths, e := filepath.Glob(filepath.Join(parent, ".harbor-world-*", "world"))
			if e != nil || len(paths) != 1 {
				t.Fatalf("stage: %v %v", paths, e)
			}
			path, e := windows.UTF16PtrFromString(paths[0])
			if e != nil {
				return e
			}
			handle, e := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
			if e != nil {
				return e
			}
			time.AfterFunc(150*time.Millisecond, func() { windows.CloseHandle(handle) })
		}
		return nil
	}
	if e := publishPrismWorld(context.Background(), src, parent, "Mine", guard, prismWorldInventory{}); e != nil {
		t.Fatal(e)
	}
	if checks < 2 {
		t.Fatal("did not recheck before retry")
	}
}
