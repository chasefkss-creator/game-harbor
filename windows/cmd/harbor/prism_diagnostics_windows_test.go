package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func (f prismFixture) detective(t *testing.T, op string) prismDiagnosis {
	t.Helper()
	result, err := f.run(t, op, prismRequest{Instance: "Friends"})
	if err != nil {
		t.Fatal(op, err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "PRIVATE") {
		t.Fatal("private value in response")
	}
	var d prismDiagnosis
	if err = json.Unmarshal(raw, &d); err != nil || d.Findings == nil || d.Changes == nil {
		t.Fatalf("%s malformed response %v", op, err)
	}
	return d
}

func TestPrismDetectiveWatch(t *testing.T) {
	f := newPrismFixture(t)
	game := filepath.Join(f.instance, "minecraft")
	log := filepath.Join(game, "logs", "latest.log")
	if d := f.detective(t, "diagnose"); d.State != "no-log" {
		t.Fatal(d)
	}
	putPrism(t, log, []byte("java.lang.UnsupportedClassVersionError: PRIVATE\n"))
	if d := f.detective(t, "watch"); !d.Watching || d.State != "ready" {
		t.Fatal(d)
	}
	if d := f.detective(t, "diagnose"); d.State != "unchanged" {
		t.Fatal(d)
	}
	time.Sleep(20 * time.Millisecond)
	appendLog := func(line string) {
		t.Helper()
		out, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = out.WriteString(line + "\n")
		if out.Close() != nil || err != nil {
			t.Fatal("append")
		}
	}
	appendLog("[CHAT] PRIVATE")
	if d := f.detective(t, "diagnose"); d.State != "unknown" {
		t.Fatal(d)
	}
	appendLog("java.io.IOException: No space left on device")
	if d := f.detective(t, "diagnose"); d.State != "found" || len(d.Findings) != 1 || d.Findings[0] != (prismFinding{"disk", "log", "high"}) {
		t.Fatal(d)
	}
	appendLog("[Launcher] Process exited with code 1\n[Launcher] Process exited with code 0")
	if d := f.detective(t, "diagnose"); d.State != "success" || !d.Previous || len(d.Findings) > 0 {
		t.Fatal(d)
	}
	// Same file, truncated and then grown past the old boundary.
	putPrism(t, log, []byte("VK_ERROR_DEVICE_LOST\n"+strings.Repeat("x", 100)))
	if d := f.detective(t, "diagnose"); len(d.Findings) != 1 || d.Findings[0].Code != "graphics" {
		t.Fatal(d)
	}
	if err := os.Rename(log, log+".old"); err != nil {
		t.Fatal(err)
	}
	putPrism(t, log, []byte("java.lang.OutOfMemoryError: Java heap space"))
	if d := f.detective(t, "diagnose"); len(d.Findings) != 1 || d.Findings[0].Code != "heap" {
		t.Fatal(d)
	}
	if d := f.detective(t, "clearwatch"); d.Watching {
		t.Fatal(d)
	}
	if d := f.detective(t, "detectstatus"); d.Watching {
		t.Fatal(d)
	}
}

func TestPrismDetectiveWorking(t *testing.T) {
	f := newPrismFixture(t)
	log := filepath.Join(f.instance, "minecraft", "logs", "latest.log")
	putPrism(t, log, []byte("java.nio.file.AccessDeniedException: PRIVATE\nProcess exited with code 0\n"))
	if d := f.detective(t, "working"); !d.Baseline || d.State != "ready" {
		t.Fatal(d)
	}
	if d := f.detective(t, "watch"); !d.Watching || !d.Baseline {
		t.Fatal(d)
	}
	time.Sleep(20 * time.Millisecond)
	putPrism(t, filepath.Join(f.mods, "b.jar.disabled"), []byte("changed but not enabled"))
	if d := f.detective(t, "diagnose"); len(d.Changes) != 0 {
		t.Fatal(d)
	}
	putPrism(t, filepath.Join(f.mods, "PRIVATE.jar"), fabricJar(t, "PRIVATE", "26.4"))
	putPrism(t, filepath.Join(f.instance, "instance.cfg"), []byte("[General]\nMaxMemAlloc=6144\nJavaPath=C:/PRIVATE/bin/java\n"))
	putPrism(t, filepath.Join(f.instance, "mmc-pack.json"), []byte(`{"components":[{"uid":"net.minecraft","version":"26.4"},{"uid":"net.fabricmc.fabric-loader","version":"0.20.2"}]}`))
	putPrism(t, log, []byte("java.nio.file.AccessDeniedException: PRIVATE\njava.lang.UnsupportedClassVersionError: PRIVATE\n"))
	d := f.detective(t, "diagnose")
	if !slices.Equal(d.Changes, []string{"minecraft", "loader", "java", "memory", "mods"}) || len(d.Findings) != 2 || d.Findings[0].Code != "java" || d.Findings[1].Confidence != "medium" {
		t.Fatal(d)
	}
	files, err := os.ReadDir(f.app.home)
	if err != nil || len(files) != 1 {
		t.Fatal("unexpected state files", err)
	}
	raw, err := os.ReadFile(filepath.Join(f.app.home, files[0].Name()))
	if err != nil || strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), "Friends") {
		t.Fatal("private value in local state")
	}
	if d = f.detective(t, "clearbaseline"); d.Baseline || !d.Watching {
		t.Fatal(d)
	}
	if d = f.detective(t, "diagnose"); len(d.Changes) != 0 {
		t.Fatal(d)
	}
}

func TestPrismDetectiveIsolation(t *testing.T) {
	f := newPrismFixture(t)
	f.detective(t, "watch")
	other := filepath.Join(f.root, "Other")
	putPrism(t, filepath.Join(other, "minecraft", "logs", "latest.log"), []byte("java.lang.OutOfMemoryError: Java heap space"))
	if d := f.detective(t, "diagnose"); d.State != "no-log" {
		t.Fatal(d)
	}
	if err := os.Rename(f.instance, f.instance+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, f.instance); err != nil {
		t.Fatal(err)
	}
	if d := f.detective(t, "detectstatus"); d.Watching {
		t.Fatal(d)
	}
}

func TestPrismDetectiveSources(t *testing.T) {
	f := newPrismFixture(t)
	game := filepath.Join(f.instance, "minecraft")
	report := filepath.Join(game, "crash-reports", "crash-2026-12-30_01.02.03-client.txt")
	putPrism(t, report, []byte("java.lang.OutOfMemoryError: Java heap space\n"))
	f.detective(t, "watch")
	time.Sleep(20 * time.Millisecond)
	putPrism(t, filepath.Join(game, "hs_err_pid321.log"), []byte("# EXCEPTION_ACCESS_VIOLATION (0xc0000005)"))
	if d := f.detective(t, "diagnose"); len(d.Findings) != 1 || d.Findings[0] != (prismFinding{"native", "jvm", "high"}) {
		t.Fatal(d)
	}
	putPrism(t, report, []byte("java.io.IOException: No space left on device"))
	if d := f.detective(t, "diagnose"); d.State != "unknown" || len(d.Findings) > 0 {
		t.Fatal(d)
	}
	time.Sleep(20 * time.Millisecond)
	putPrism(t, filepath.Join(f.instance, "launcher.log"), []byte("[Launcher] Process exited with code 0"))
	if d := f.detective(t, "diagnose"); d.State != "success" || !d.Previous {
		t.Fatal(d)
	}
}

func TestPrismDetectiveBounds(t *testing.T) {
	f := newPrismFixture(t)
	log := filepath.Join(f.instance, "minecraft", "logs", "latest.log")
	putPrism(t, log, []byte("java.lang.UnsupportedClassVersionError\n"+strings.Repeat("x", prismSample)+"\n[CHAT] PRIVATE"))
	if d := f.detective(t, "diagnose"); d.State != "unknown" {
		t.Fatal(d)
	}
	for _, dt := range []time.Duration{-8 * 24 * time.Hour, time.Hour} {
		now := time.Now().Add(dt)
		if err := os.Chtimes(log, now, now); err != nil {
			t.Fatal(err)
		}
		if d := f.detective(t, "diagnose"); d.State != "no-log" {
			t.Fatal(d)
		}
	}
	if err := os.Link(log, log+".link"); err != nil {
		t.Skip("filesystem cannot create hard links")
	}
	if _, err := f.run(t, "watch", prismRequest{Instance: "Friends"}); err == nil {
		t.Fatal("accepted a partial watch")
	}
	if d := f.detective(t, "detectstatus"); d.Watching {
		t.Fatal("saved a partial watch")
	}
	if d := f.detective(t, "diagnose"); !d.Skipped || len(d.Findings) > 0 {
		t.Fatal(d)
	}
}
