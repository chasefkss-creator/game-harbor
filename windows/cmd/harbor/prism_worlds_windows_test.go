package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"slices"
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
	prismStart = func(...string) (func() error, error) { started = true; return nil, nil }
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

func TestVerifyPrismWorld(t *testing.T) {
	f := newPrismFixture(t)
	b := newBackupsFixture(t)
	saves := filepath.Join(f.instance, "minecraft", "saves")
	world := filepath.Join(saves, "Mine")
	putPrism(t, filepath.Join(world, "level.dat"), []byte("world"))
	putPrism(t, filepath.Join(world, "region", "r.0.0.mca"), []byte("before"))
	w := b.worldNamed("prism", "Mine")
	q := backupsRequest{Game: "prism", World: w.ID}
	if err := b.call("manual", q); err != nil {
		t.Fatal(err)
	}
	c := b.worldNamed("prism", "Mine").Copies[0]
	q.Copy = c.ID
	if err := b.call("verify", q); err != nil || !strings.Contains(currentJob().Message, "Checksum matched") || currentJob().Done != 11 {
		t.Fatal(err, currentJob())
	}
	region := filepath.Join(c.path, "region", "r.0.0.mca")
	putPrism(t, region, []byte("edited"))
	if err := b.call("verify", q); err == nil || err.Error() != errPrismChecksum.Error() {
		t.Fatal("accepted same-size edit", err)
	}
	disk := t.TempDir()
	d := drive{root: disk, Label: "Test disk", Free: 1 << 30}
	if err := f.app.exportCopy(context.Background(), w, c, d, func(int64) {}); err != errPrismChecksum {
		t.Fatal("exported edited copy", err)
	}
	if items, err := os.ReadDir(filepath.Join(disk, driveFolder)); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	q.Name = "Unsafe"
	if err := b.call("restore", q); err == nil || err.Error() != errPrismChecksum.Error() {
		t.Fatal("restored edited copy", err)
	}
	if _, err := os.Stat(filepath.Join(saves, q.Name)); !os.IsNotExist(err) {
		t.Fatal("unexpected restore", err)
	}
	if data, err := os.ReadFile(region); err != nil || string(data) != "edited" {
		t.Fatal("changed the backup", err)
	}
	putPrism(t, c.path+".sha256", bytes.Repeat([]byte("a"), 65))
	if err := b.call("verify", q); err == nil || !strings.Contains(err.Error(), "saved checksum cannot be read") {
		t.Fatal("accepted malformed checksum", err)
	}
	if err := os.Remove(c.path + ".sha256"); err != nil {
		t.Fatal(err)
	}
	if err := b.call("verify", q); err != nil || !strings.Contains(currentJob().Message, "Basic check only") {
		t.Fatal("legacy check", err, currentJob())
	}
	if err := os.Remove(filepath.Join(c.path, "level.dat")); err != nil {
		t.Fatal(err)
	}
	if err := b.call("verify", q); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatal("missing level.dat", err)
	}
	if err := b.call("verify", backupsRequest{Game: "valheim"}); err == nil {
		t.Fatal("accepted unsupported game")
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
	prismStart = func(...string) (func() error, error) { started = true; return nil, nil }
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

func TestPlayRestoredWorld(t *testing.T) {
	f := newPrismFixture(t)
	b := newBackupsFixture(t)
	f.app.home = b.home
	var raw bytes.Buffer
	out := gzip.NewWriter(&raw)
	out.Write([]byte("\x0a\x00\x00\x0a\x00\x04Data\x03\x00\x01n\x00\x00\x00\x01\x08\x00\x09LevelName\x00\x04Home\x00\x00"))
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	saves := filepath.Join(f.instance, "minecraft", "saves")
	putPrism(t, filepath.Join(saves, "Mine", "level.dat"), raw.Bytes())
	w := b.worldNamed("prism", "Mine")
	if err := b.call("manual", backupsRequest{Game: "prism", World: w.ID}); err != nil {
		t.Fatal(err)
	}
	w = b.worldNamed("prism", "Mine")
	if err := b.call("restore", backupsRequest{Game: "prism", World: w.ID, Copy: w.Copies[0].ID, Name: "Different folder"}); err != nil {
		t.Fatal(err)
	}
	target := currentJob().Restored
	if target == nil || target.Title != "Home" || target.Folder != "Different folder" || target.Instance != "Friends" {
		t.Fatalf("unexpected restored world %#v", target)
	}
	q := backupsRequest{World: target.ID, Quick: true}
	if err := b.call("play", q); err == nil {
		t.Fatal("missing confirmation")
	}
	q.Confirm = true
	prismBusy = func(string) error { return errors.New("Prism open") }
	if err := b.call("play", q); err == nil || !strings.Contains(err.Error(), "Prism open") {
		t.Fatalf("busy: %v", err)
	}
	prismBusy = func(string) error { return nil }
	var started [][]string
	prismStart = func(args ...string) (func() error, error) { started = append(started, args); return nil, nil }
	if err := b.call("play", q); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(currentJob().Message, "Launch requested") || len(started) != 1 || !slices.Equal(started[0], []string{"--launch", "Friends", "--world", "Different folder"}) {
		t.Fatal(started)
	}
	if restored := b.worldNamed("prism", "Different folder"); len(restored.Copies) != 1 || restored.Copies[0].Kind != "start" {
		t.Fatal(restored)
	}
	q.Quick = false
	if err := b.call("play", q); err != nil || len(started) != 2 || !slices.Equal(started[1], []string{"-l", "Friends"}) {
		t.Fatal(err, started)
	}
	putPrism(t, filepath.Join(saves, "Different folder", "level.dat"), []byte("changed"))
	q.Quick = true
	if err := b.call("play", q); err == nil || len(started) != 2 {
		t.Fatal("launched changed world", err)
	}
}

func TestPrismServerCopy(t *testing.T) {
	f := newPrismFixture(t)
	b := newBackupsFixture(t)
	source := filepath.Join(f.instance, "minecraft", "saves", "Island")
	var level bytes.Buffer
	zip := gzip.NewWriter(&level)
	zip.Write([]byte("\x0a\x00\x00\x0a\x00\x04Data\x0a\x00\x07Version\x08\x00\x04Name\x00\x061.21.4\x00\x00\x00"))
	zip.Close()
	putPrism(t, filepath.Join(source, "level.dat"), level.Bytes())
	putPrism(t, filepath.Join(source, "session.lock"), []byte("lock"))
	q := backupsRequest{Game: "prism", World: b.worldNamed("prism", "Island").ID}
	if err := b.call("manual", q); err != nil {
		t.Fatal(err)
	}
	c := b.worldNamed("prism", "Island").Copies[0]
	q.Copy = c.ID
	if err := b.call("serverPlan", q); err != nil {
		t.Fatal(err)
	}
	q.Template = "vanilla"
	q.Name = "Server island"
	q.Version = "1.21.4"
	if b.call("serverCopy", q) == nil {
		t.Fatal("missing confirmation")
	}
	q.Confirm = true
	if err := b.call("serverCopy", q); err != nil {
		t.Fatal(err)
	}
	w := b.worldNamed("minecraft", q.Name)
	folder := filepath.Join(b.home, "world-"+w.ID, "world")
	for _, dir := range []string{source, folder} {
		if data, err := os.ReadFile(filepath.Join(dir, "level.dat")); err != nil || !bytes.Equal(data, level.Bytes()) {
			t.Fatal("missing world", err)
		}
	}
	if _, err := os.Stat(filepath.Join(folder, "session.lock")); !os.IsNotExist(err) {
		t.Fatal("lock copied")
	}
	q.Version = "1.21.1"
	if b.call("serverCopy", q) == nil {
		t.Fatal("accepted wrong version")
	}
	q.Version = "1.21.4"
	putPrism(t, filepath.Join(c.path, "extra"), []byte("changed"))
	if b.call("serverCopy", q) == nil {
		t.Fatal("accepted damaged backup")
	}
}
