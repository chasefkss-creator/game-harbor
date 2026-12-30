package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrismClientChecks(t *testing.T) {
	f := newPrismFixture(t)
	q := prismRequest{Instance: "Friends"}
	run := func(op string) map[string]any {
		t.Helper()
		result, err := f.run(t, op, q)
		raw, _ := json.Marshal(result)
		if err != nil || strings.Contains(string(raw), "PRIVATE") {
			t.Fatalf("%s: %v, %s", op, err, raw)
		}
		return result
	}
	putPrism(t, filepath.Join(filepath.Dir(f.root), "prismlauncher.cfg"), []byte("[General]\nJavaVersion=1.8.0_321\nJavaArchitecture=32\nMaxMemAlloc=4096\nJvmArgs=-Xmx5G PRIVATE\nWrapperCommand=PRIVATE\n"))
	d := run("clientruntime")
	if d["major"] != float64(8) || d["bits"] != float64(32) || d["maximum"] != float64(4096) || d["heapFlags"] != true || d["hooks"] != true {
		t.Fatal(d)
	}
	putPrism(t, filepath.Join(f.instance, "instance.cfg"), []byte("[General]\nOverrideJavaLocation=true\nJavaPath=PRIVATE\nJavaVersion=21.0.6+7\nJavaRealArchitecture=amd64\nOverrideJavaArgs=true\nOverrideCommands=true\n"))
	d = run("clientruntime")
	if d["major"] != float64(21) || d["bits"] != float64(64) || d["override"] != true || d["heapFlags"] != false || d["hooks"] != false {
		t.Fatal(d)
	}
	putPrism(t, filepath.Join(f.instance, "minecraft", "logs", "latest.log"), []byte(strings.Repeat("java.lang.OutOfMemoryError: Java heap space PRIVATE\n", 36)+"[CHAT] MissingModsException PRIVATE\nProcess exited with code 0\n"))
	logs := run("liveevents")["logs"].([]any)
	events := logs[0].(map[string]any)["events"].([]any)
	if len(events) != 24 || events[22] != "heap" || events[23] != "success" {
		t.Fatal(logs)
	}
	putPrism(t, filepath.Join(f.mods, "a.jar"), modArchive(t, "fabric.mod.json", "{\"id\":\"main\",\"provides\":[\"alias\"],\"depends\":{\"lib\":\"PRIVATE\"},\"suggests\":{\"optional\":\"*\"}}"))
	revision, ids := f.inspect(t)
	q.Revision, q.IDs, q.Source = revision, []string{ids["a.jar"]}, "isolation"
	matches := run("identify")["matches"].([]any)
	meta := matches[0].(map[string]any)["fabric"].(map[string]any)
	if len(meta["provides"].([]any)) != 2 || len(meta["requires"].([]any)) != 1 || meta["requires"].([]any)[0] != "lib" {
		t.Fatal(meta)
	}
}
