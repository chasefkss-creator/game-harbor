package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type prismFixture struct {
	app                             *app
	root, instance, mods, downloads string
}

func fabricJar(t *testing.T, id, game string) []byte {
	t.Helper()
	return modArchive(t, "fabric.mod.json", `{"id":"`+id+`","name":"`+id+`","version":"1","depends":{"minecraft":"`+game+`"}}`)
}

func putPrism(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func newPrismFixture(t *testing.T) prismFixture {
	t.Helper()
	data := t.TempDir()
	t.Setenv("APPDATA", data)
	f := prismFixture{app: &app{home: filepath.Join(data, "Harbor")}, root: filepath.Join(data, "PrismLauncher", "instances"), downloads: filepath.Join(data, "Downloads")}
	f.instance = filepath.Join(f.root, "Friends")
	f.mods = filepath.Join(f.instance, "minecraft", "mods")
	busy, downloads, start := prismBusy, prismDownloads, prismStart
	prismBusy = func(string) error { return nil }
	prismDownloads = func() (string, error) { return f.downloads, nil }
	prismStart = func(string) (func() error, error) { t.Error("started Prism"); return nil, nil }
	t.Cleanup(func() { prismBusy, prismDownloads, prismStart = busy, downloads, start })
	putPrism(t, filepath.Join(f.instance, "instance.cfg"), []byte("[General]\r\n; keep comment\r\nname=Friday\r\nPreLaunchCommand=calc.exe\r\nInstanceAccountId=secret\r\nManagedPackID=abc\r\n[UI]\r\nMaxMemAlloc=9\r\n"))
	putPrism(t, filepath.Join(f.instance, "mmc-pack.json"), []byte(`{"formatVersion":1,"components":[{"uid":"net.minecraft","version":"26.3"},{"uid":"net.fabricmc.fabric-loader","version":"0.20.1"}]}`))
	putPrism(t, filepath.Join(f.instance, "minecraft", "options.txt"), []byte("private"))
	putPrism(t, filepath.Join(f.mods, "a.jar"), fabricJar(t, "one", "26.3"))
	putPrism(t, filepath.Join(f.mods, "b.jar.disabled"), fabricJar(t, "two", "26.3"))
	putPrism(t, filepath.Join(f.mods, ".index", "a.pw.toml"), []byte("filename = 'a.jar'\nname = 'Mod One'\n[download]\nurl = ''\n"))
	putPrism(t, filepath.Join(f.mods, ".index", "b.pw.toml"), []byte("filename = \"b.jar\"\nname = \"Two\"\n"))
	putPrism(t, filepath.Join(f.downloads, "new.jar"), fabricJar(t, "three", ">=26.1"))
	return f
}

func (f prismFixture) run(t *testing.T, op string, q prismRequest) (map[string]any, error) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		raw, _ := json.Marshal(q)
		value, err := f.app.prismTools(op, string(raw))
		if err != nil {
			return nil, err
		}
		raw, err = json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err = json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		job, waiting := result["job"].(string)
		if !waiting {
			return result, nil
		}
		if time.Now().After(deadline) {
			t.Fatal("Prism job timed out")
		}
		op, q = "poll", prismRequest{Job: job}
		time.Sleep(5 * time.Millisecond)
	}
}

func (f prismFixture) inspect(t *testing.T) (string, map[string]string) {
	t.Helper()
	result, err := f.run(t, "inspect", prismRequest{Instance: "Friends"})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, row := range result["mods"].([]any) {
		m := row.(map[string]any)
		ids[m["file"].(string)] = m["id"].(string)
	}
	return result["revision"].(string), ids
}

func (f prismFixture) noLeftovers(t *testing.T) {
	t.Helper()
	left, _ := filepath.Glob(filepath.Join(f.root, ".harbor-copy-*"))
	if len(left) != 0 {
		t.Fatal("unfinished copies remain", left)
	}
}

func prismExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestPrismDuplicate(t *testing.T) {
	f := newPrismFixture(t)
	revision, _ := f.inspect(t)
	q := prismRequest{Instance: "Friends", Revision: revision, Name: "Second night", Confirm: true}
	result, err := f.run(t, "duplicate", q)
	if err != nil || result["instance"] != "Second night" {
		t.Fatal(result, err)
	}
	copied := filepath.Join(f.root, "Second night")
	raw, err := os.ReadFile(filepath.Join(copied, "instance.cfg"))
	if err != nil {
		t.Fatal(err)
	}
	config := string(raw)
	for _, bad := range []string{"calc", "secret", "PreLaunch", "MaxMem"} {
		if strings.Contains(config, bad) {
			t.Fatalf("copied private setting %s: %s", bad, config)
		}
	}
	if !strings.Contains(config, "name=Second night\n") || !strings.Contains(config, "ManagedPackID=abc\n") {
		t.Fatal(config)
	}
	for path, want := range map[string]bool{
		"mmc-pack.json": true, "minecraft/mods/a.jar": true, "minecraft/mods/.index/a.pw.toml": true,
		"minecraft/mods/b.jar.disabled": false, "minecraft/mods/.index/b.pw.toml": false, "minecraft/options.txt": false,
	} {
		if prismExists(filepath.Join(copied, filepath.FromSlash(path))) != want {
			t.Errorf("%s: want present=%v", path, want)
		}
	}
	for _, name := range []string{"", "second NIGHT", "../x", `a\b`, "NUL", "com1", " a", "a ", "a:b", "-x", strings.Repeat("a", 49)} {
		q.Name = name
		if _, err := f.run(t, "duplicate", q); err == nil {
			t.Errorf("accepted name %q", name)
		}
	}
	q.Name, q.Confirm = "Third", false
	if _, err := f.run(t, "duplicate", q); err == nil {
		t.Error("copied without confirmation")
	}
	f.noLeftovers(t)
}

func TestPrismMemory(t *testing.T) {
	f := newPrismFixture(t)
	path := filepath.Join(f.instance, "instance.cfg")
	before, _ := os.ReadFile(path)
	revision, _ := f.inspect(t)
	on := true
	q := prismRequest{Instance: "Friends", Revision: revision, Override: &on, Minimum: 512, Maximum: 900, Confirm: true}
	if _, err := f.run(t, "memory", q); err == nil {
		t.Fatal("accepted a low maximum")
	}
	q.Maximum = 4096
	result, err := f.run(t, "memory", q)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	want := strings.Replace(string(before), "[UI]", "OverrideMemory=true\r\nMinMemAlloc=512\r\nMaxMemAlloc=4096\r\n[UI]", 1)
	if string(after) != want {
		t.Fatalf("%q", after)
	}
	saved, err := os.ReadFile(filepath.Join(f.app.home, "prism-backups", "Friends", result["backup"].(string), "instance.cfg"))
	if err != nil || !bytes.Equal(saved, before) {
		t.Fatal("backup differs", err)
	}
	if _, err = f.run(t, "memory", q); err == nil {
		t.Fatal("accepted an old revision")
	}
}

func TestPrismToggle(t *testing.T) {
	f := newPrismFixture(t)
	original, _ := os.ReadFile(filepath.Join(f.mods, "a.jar"))
	revision, ids := f.inspect(t)
	off, on := false, true
	result, err := f.run(t, "toggle", prismRequest{Instance: "Friends", Revision: revision, Mod: ids["a.jar"], Enabled: &off, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := os.ReadFile(filepath.Join(f.mods, "a.jar.disabled"))
	if err != nil || !bytes.Equal(moved, original) || prismExists(filepath.Join(f.mods, "a.jar")) {
		t.Fatal("mod was not turned off", err)
	}
	saved, err := os.ReadFile(filepath.Join(f.app.home, "prism-backups", "Friends", result["backup"].(string), "a.jar"))
	if err != nil || !bytes.Equal(saved, original) {
		t.Fatal("backup differs", err)
	}

	// Turning on a mod must not replace an existing file.
	putPrism(t, filepath.Join(f.mods, "b.jar"), []byte("keep"))
	result, err = f.run(t, "inspect", prismRequest{Instance: "Friends"})
	if err != nil {
		t.Fatal(err)
	}
	disabled := ""
	for _, row := range result["mods"].([]any) {
		if m := row.(map[string]any); m["file"] == "b.jar" && m["enabled"] == false {
			disabled = m["id"].(string)
		}
	}
	_, err = f.run(t, "toggle", prismRequest{Instance: "Friends", Revision: result["revision"].(string), Mod: disabled, Enabled: &on, Confirm: true})
	kept, _ := os.ReadFile(filepath.Join(f.mods, "b.jar"))
	if err == nil || string(kept) != "keep" || !prismExists(filepath.Join(f.mods, "b.jar.disabled")) {
		t.Fatal("replaced an existing mod", err)
	}
}

func TestPrismLocalMod(t *testing.T) {
	f := newPrismFixture(t)
	revision, _ := f.inspect(t)
	pick := func(name string) string {
		t.Helper()
		listed, err := f.run(t, "downloads", prismRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range listed["files"].([]any) {
			if m := row.(map[string]any); m["file"] == name {
				return m["id"].(string)
			}
		}
		t.Fatal("missing download", name)
		return ""
	}
	review := func(name string) (map[string]any, error) {
		t.Helper()
		return f.run(t, "local", prismRequest{Instance: "Friends", Revision: revision, File: pick(name)})
	}
	plan, err := review("new.jar")
	if err != nil || plan["id"] != "three" {
		t.Fatal(plan, err)
	}
	add := prismRequest{Instance: "Friends", Plan: plan["plan"].(string), Name: "With three", Confirm: true}
	if _, err = f.run(t, "add", add); err != nil {
		t.Fatal(err)
	}
	if !prismExists(filepath.Join(f.root, "With three", "minecraft", "mods", "new.jar")) || prismExists(filepath.Join(f.mods, "new.jar")) {
		t.Fatal("mod was added to the wrong profile")
	}
	add.Name = "Again"
	if _, err = f.run(t, "add", add); err == nil {
		t.Fatal("used a review twice")
	}

	// A file changed after review is refused.
	if plan, err = review("new.jar"); err != nil {
		t.Fatal(err)
	}
	putPrism(t, filepath.Join(f.downloads, "new.jar"), fabricJar(t, "changed", "26.3"))
	add.Plan = plan["plan"].(string)
	if _, err = f.run(t, "add", add); err == nil {
		t.Fatal("added a changed file")
	}
	putPrism(t, filepath.Join(f.downloads, "same.jar"), fabricJar(t, "one", "26.3"))
	putPrism(t, filepath.Join(f.downloads, "old.jar"), fabricJar(t, "old", "<26.1"))
	for _, name := range []string{"same.jar", "old.jar"} {
		if _, err = review(name); err == nil {
			t.Error("accepted", name)
		}
	}
	f.noLeftovers(t)
}

func TestCopyPrismForMods(t *testing.T) {
	f := newPrismFixture(t)
	jar, record := fabricJar(t, "web", "26.3"), []byte("filename = \"web.jar\"\nname = \"Web\"\n")
	id, err := copyPrismForMods("Friends", "Web copy", map[string][]byte{"web.jar": jar, ".index/web.pw.toml": record})
	if err != nil || id != "Web copy" {
		t.Fatal(id, err)
	}
	mods := filepath.Join(f.root, id, "minecraft", "mods")
	for path, want := range map[string][]byte{"web.jar": jar, ".index/web.pw.toml": record} {
		if raw, err := os.ReadFile(filepath.Join(mods, filepath.FromSlash(path))); err != nil || !bytes.Equal(raw, want) {
			t.Error(path, err)
		}
	}
	for label, extras := range map[string]map[string][]byte{
		"empty":            {},
		"parent":           {"../web.jar": jar},
		"backslash":        {`..\web.jar`: jar},
		"nested":           {"x/web.jar": jar},
		"stream":           {"web.jar:x.jar": jar},
		"device":           {"NUL.jar": jar},
		"type":             {"web.exe": jar},
		"index escape":     {"web.jar": jar, ".index/../web.pw.toml": record},
		"case":             {"web.jar": jar, "WEB.jar": jar},
		"collision":        {"A.jar": jar},
		"index collision":  {"web.jar": jar, ".index/A.pw.toml": record},
		"orphan record":    {".index/web.pw.toml": record},
		"not a mod":        {"web.jar": []byte("text")},
		"duplicate mod ID": {"web.jar": fabricJar(t, "one", "26.3")},
		"wrong game":       {"web.jar": fabricJar(t, "web", "1.20.x")},
	} {
		if _, err := copyPrismForMods("Friends", "Bad", extras); err == nil {
			t.Error("accepted", label)
		}
		if prismExists(filepath.Join(f.root, "Bad")) {
			t.Fatal("published", label)
		}
	}
	f.noLeftovers(t)
}

func TestPrismLocksAndLaunch(t *testing.T) {
	f := newPrismFixture(t)
	revision, _ := f.inspect(t)
	prismBusy = func(string) error { return errors.New("busy") }
	if _, err := copyPrismForMods("Friends", "Busy", map[string][]byte{"web.jar": fabricJar(t, "web", "26.3")}); err == nil {
		t.Error("copied while Prism was open")
	}
	var started []string
	prismStart = func(id string) (func() error, error) { started = append(started, id); return nil, nil }
	q := prismRequest{Instance: "Friends", Revision: revision, Confirm: true}
	if _, err := f.run(t, "launch", q); err == nil || len(started) != 0 {
		t.Fatal("launched while Prism was open")
	}
	prismBusy = func(string) error { return nil }
	if _, err := f.run(t, "launch", q); err != nil || len(started) != 1 || started[0] != "Friends" {
		t.Fatal(started, err)
	}
	q.Revision = strings.Repeat("0", 64)
	if _, err := f.run(t, "launch", q); err == nil {
		t.Error("launched a changed profile")
	}
	for _, id := range []string{"", "..", "-l", `..\Friends`, "C:x", "Friends.", "missing"} {
		if _, err := f.run(t, "inspect", prismRequest{Instance: id}); err == nil {
			t.Errorf("accepted %q", id)
		}
	}
	if _, err := f.app.prismTools("inspect", `{"Command":"calc"}`); err == nil {
		t.Error("accepted an unknown field")
	}
}

func TestPrismRules(t *testing.T) {
	for _, test := range []struct {
		rule, game string
		want       bool
	}{
		{`"26.3"`, "26.3", true}, {`"26.3"`, "26.3.1", false}, {`"26.x"`, "26.3", true}, {`"1.21.x"`, "1.21", true},
		{`"1.21.x"`, "1.20.6", false}, {`">=1.21 <1.21.5"`, "1.21.5", false}, {`[">=26.3","1.21.1"]`, "1.21.1", true},
		{`"~1.20"`, "26.3", true}, {`"*"`, "26.3", true}, {``, "26.3", true},
	} {
		if got := fabricGameAllowed(json.RawMessage(test.rule), test.game); got != test.want {
			t.Errorf("%s on %s: %v", test.rule, test.game, got)
		}
	}
	dir := `C:\Users\Me\AppData\Roaming\PrismLauncher\instances`
	for command, want := range map[string]bool{
		`javaw -Djava.library.path=c:/users/me/appdata/roaming/prismlauncher/INSTANCES/One/natives x`: true,
		`javaw -cp NewLaunch.jar org.prismlauncher.EntryPoint`:                                        true,
		`java -jar server.jar nogui`:                                                                  false,
	} {
		if prismGameCommand(command, dir) != want {
			t.Error(command)
		}
	}
	// The command line of this process exercises the native query.
	command, running, err := prismCommand(uint32(os.Getpid()))
	if err != nil || !running || !strings.Contains(strings.ToLower(command), "test") {
		t.Fatal(command, running, err)
	}
	if free, err := prismFree(t.TempDir()); err != nil || free == 0 {
		t.Fatal(free, err)
	}
}
