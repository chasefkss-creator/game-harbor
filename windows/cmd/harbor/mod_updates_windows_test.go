package main

import (
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fakeUpdates struct {
	releases  map[string]map[string]any
	files     map[string][]byte
	filters   []string
	downloads int
}

// extra adds fields to the descriptor, such as `,"breaks":{"a":"*"}`.
func (s *fakeUpdates) publish(t *testing.T, project, release, kind string, month int, mod string, extra ...string) {
	// Releases of one mod must differ in their bytes.
	data := modArchive(t, "fabric.mod.json", `{"id":"`+mod+`","version":"`+release+`"`+strings.Join(extra, "")+`}`)
	name := release + ".jar"
	s.files[release] = data
	s.releases[release] = map[string]any{"id": release, "project_id": project, "name": release, "version_number": release,
		"version_type": kind, "status": "listed", "date_published": fmt.Sprintf("2026-%02d-01T00:00:00.5Z", month),
		"loaders": []string{"fabric"}, "game_versions": []string{"26.3"}, "dependencies": []any{}, "environment": "client_and_server",
		"files": []any{map[string]any{"primary": true, "filename": name, "size": len(data),
			"url":    "https://cdn.modrinth.com/data/" + project + "/versions/" + release + "/" + name,
			"hashes": map[string]string{"sha1": fmt.Sprintf("%x", sha1.Sum(data)), "sha512": fmt.Sprintf("%x", sha512.Sum512(data))}}}}
}

func (s *fakeUpdates) depend(release string, wanted ...[2]string) {
	deps := []any{}
	for _, w := range wanted {
		dep := map[string]any{"dependency_type": "required", "project_id": w[0]}
		if w[1] != "" {
			dep["version_id"] = w[1]
		}
		deps = append(deps, dep)
	}
	s.releases[release]["dependencies"] = deps
}

func (s *fakeUpdates) reply(t *testing.T, r *http.Request) (int, string) {
	encode := func(v any) (int, string) {
		raw, _ := json.Marshal(v)
		return 200, string(raw)
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.URL.Host == "cdn.modrinth.com":
		s.downloads++
		return 200, string(s.files[parts[3]])
	case r.Method == "POST":
		body, _ := io.ReadAll(r.Body)
		var q struct {
			Hashes   []string
			Types    []string `json:"version_types"`
			Loaders  []string
			Versions []string `json:"game_versions"`
		}
		if json.Unmarshal(body, &q) != nil {
			t.Error("bad query")
		}
		update := r.URL.Path == "/v2/version_files/update"
		if !update && r.URL.Path != "/v2/version_files" {
			t.Error("unexpected query", r.URL.Path)
		}
		if update {
			s.filters = append(s.filters, strings.Join(q.Loaders, ",")+" "+strings.Join(q.Versions, ",")+" "+strings.Join(q.Types, ","))
		}
		found := map[string]any{}
		for _, hash := range q.Hashes {
			for id, data := range s.files {
				if fmt.Sprintf("%x", sha512.Sum512(data)) != hash {
					continue
				}
				row := s.releases[id]
				if update {
					var best map[string]any
					for _, other := range s.releases {
						if other["project_id"] == row["project_id"] && slices.Contains(q.Types, other["version_type"].(string)) &&
							overlaps(other["loaders"], q.Loaders) && overlaps(other["game_versions"], q.Versions) &&
							(best == nil || other["date_published"].(string) > best["date_published"].(string)) {
							best = other
						}
					}
					if best == nil {
						continue
					}
					row = best
				}
				found[hash] = row
			}
		}
		return encode(found)
	case len(parts) == 3 && parts[1] == "version":
		return encode(s.releases[parts[2]])
	case len(parts) == 4 && parts[1] == "project" && parts[3] == "version":
		var loaders, games []string
		json.Unmarshal([]byte(r.URL.Query().Get("loaders")), &loaders)
		json.Unmarshal([]byte(r.URL.Query().Get("game_versions")), &games)
		rows := []any{}
		for _, row := range s.releases {
			if row["project_id"] == parts[2] && overlaps(row["loaders"], loaders) && overlaps(row["game_versions"], games) {
				rows = append(rows, row)
			}
		}
		return encode(rows)
	}
	if len(parts) != 3 || parts[1] != "project" {
		t.Error("unexpected request", r.URL.Path)
	}
	id := path.Base(r.URL.Path)
	return encode(map[string]any{"id": id, "slug": strings.ToLower(id), "title": id, "status": "approved", "project_type": "mod"})
}

func overlaps(have any, want []string) bool {
	return slices.ContainsFunc(have.([]string), func(v string) bool { return slices.Contains(want, v) })
}

func updateFixture(t *testing.T) (prismFixture, *fakeUpdates, map[string]string) {
	f := newPrismFixture(t)
	old := sourceEnvKey
	sourceEnvKey = ""
	t.Cleanup(func() { sourceEnvKey = old })
	s := &fakeUpdates{releases: map[string]map[string]any{}, files: map[string][]byte{}}
	s.publish(t, "AlphaMod", "AlphaR01", "release", 1, "alpha")
	s.publish(t, "AlphaMod", "AlphaR02", "release", 5, "alpha")
	s.publish(t, "AlphaMod", "AlphaR03", "beta", 6, "alpha")
	s.publish(t, "LibrMod1", "LibrRe01", "release", 1, "lib")
	s.publish(t, "LibrMod1", "LibrRe02", "release", 3, "lib")
	s.publish(t, "LibrMod1", "LibrRe03", "release", 7, "lib")
	s.publish(t, "ExtraMod", "ExtraR01", "release", 2, "extra")
	s.depend("AlphaR02", [2]string{"LibrMod1", "LibrRe02"}, [2]string{"ExtraMod", ""})
	putPrism(t, filepath.Join(f.mods, "AlphaR01.jar"), s.files["AlphaR01"])
	putPrism(t, filepath.Join(f.mods, "LibrRe01.jar"), s.files["LibrRe01"])
	stubMods(t, func(r *http.Request) (int, string) { return s.reply(t, r) })
	_, ids := f.inspect(t)
	return f, s, ids
}

func checkUpdatesNow(t *testing.T, f prismFixture, ids map[string]string) (prismRequest, map[string]map[string]any) {
	t.Helper()
	rev, _ := f.inspect(t)
	q := prismRequest{Instance: "Friends", Revision: rev, Confirm: true, IDs: []string{ids["a.jar"], ids["AlphaR01.jar"], ids["LibrRe01.jar"]}}
	result, err := f.run(t, "updates", q)
	if err != nil {
		t.Fatal(err)
	}
	if result["apply"] != true {
		t.Fatal(result)
	}
	q.Check = result["check"].(string)
	rows := map[string]map[string]any{}
	for _, row := range result["updates"].([]any) {
		m := row.(map[string]any)
		rows[m["id"].(string)] = m
	}
	return q, rows
}

// tree holds every file and its contents.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		files[p] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func modNames(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return strings.Join(names, ",")
}

func TestPrismUpdatesReviewAndCopy(t *testing.T) {
	f, s, ids := updateFixture(t)
	game := filepath.Dir(f.mods)
	putPrism(t, filepath.Join(game, "config", "iris", "shader.properties"), []byte("on"))
	putPrism(t, filepath.Join(game, "saves", "World", "level.dat"), []byte("world"))
	// A hard link stands in for any entry Harbor refuses to read.
	if err := os.Link(filepath.Join(game, "saves", "World", "level.dat"), filepath.Join(game, "config", "linked.dat")); err != nil {
		t.Fatal(err)
	}
	before := tree(t, filepath.Dir(game))
	q, rows := checkUpdatesNow(t, f, ids)
	if rows[ids["AlphaR01.jar"]]["to"] != "AlphaR02" || rows[ids["LibrRe01.jar"]]["to"] != "LibrRe03" ||
		rows[ids["a.jar"]]["state"] != "unknown" || !slices.Equal(s.filters, []string{"fabric 26.3 release"}) {
		t.Fatal(rows, s.filters)
	}
	unconfirmed := q
	unconfirmed.Confirm = false
	if _, err := f.run(t, "updates", unconfirmed); err == nil {
		t.Fatal("no consent")
	}
	review := q
	review.IDs = []string{ids["a.jar"]}
	if _, err := f.run(t, "updateplan", review); err == nil {
		t.Fatal("unavailable update accepted")
	}
	review.IDs = []string{ids["AlphaR01.jar"]}
	result, err := f.run(t, "updateplan", review)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, row := range result["mods"].([]any) {
		m := row.(map[string]any)
		got = append(got, fmt.Sprint(m["old"], ">", m["file"], ":", m["why"]))
	}
	slices.Sort(got)
	want := []string{">ExtraR01.jar:New, needed by AlphaMod", "AlphaR01.jar>AlphaR02.jar:", "LibrRe01.jar>LibrRe02.jar:Needed by AlphaMod"}
	if !slices.Equal(got, want) || result["plan"] == "" {
		t.Fatal(got)
	}
	s.depend("AlphaR02", [2]string{"LibrMod1", "LibrRe01"})
	pinned := q
	pinned.IDs = []string{ids["AlphaR01.jar"], ids["LibrRe01.jar"]}
	held, err := f.run(t, "updateplan", pinned)
	if err != nil || len(held["mods"].([]any)) != 1 || !strings.Contains(held["message"].(string), "LibrMod1 stays as it is") {
		t.Fatal(held, err)
	}
	apply := prismRequest{Instance: "Friends", Plan: result["plan"].(string), Name: "Updated", Confirm: true}
	made, err := f.run(t, "updatecopy", apply)
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(f.root, made["instance"].(string), "minecraft", "mods")
	if names := modNames(t, copied); names != "AlphaR02.jar,ExtraR01.jar,LibrRe02.jar,a.jar" {
		t.Fatal(names)
	}
	if !maps.Equal(tree(t, filepath.Dir(game)), before) {
		t.Fatal("original changed")
	}
	for name, want := range map[string]string{"options.txt": "private", "config/iris/shader.properties": "on"} {
		if raw, err := os.ReadFile(filepath.Join(filepath.Dir(copied), name)); err != nil || string(raw) != want {
			t.Fatal(name, string(raw), err)
		}
	}
	for _, name := range []string{"saves", "config/linked.dat"} {
		if _, err := os.Lstat(filepath.Join(filepath.Dir(copied), name)); !os.IsNotExist(err) {
			t.Fatal("copied", name)
		}
	}
	if made["skipped"] != float64(1) {
		t.Fatal(made)
	}
	apply.Name = "Again"
	if _, err := f.run(t, "updatecopy", apply); err == nil {
		t.Fatal("approval reused")
	}
}

func TestPrismUpdatesConflictingPins(t *testing.T) {
	f, s, _ := updateFixture(t)
	s.publish(t, "OtherMod", "OtherR01", "release", 1, "other")
	s.publish(t, "OtherMod", "OtherR02", "release", 5, "other")
	s.depend("OtherR02", [2]string{"LibrMod1", "LibrRe03"})
	putPrism(t, filepath.Join(f.mods, "OtherR01.jar"), s.files["OtherR01"])
	rev, ids := f.inspect(t)
	q := prismRequest{Instance: "Friends", Revision: rev, Confirm: true, IDs: []string{ids["AlphaR01.jar"], ids["OtherR01.jar"]}}
	q = checked(t, f, q)
	if _, err := f.run(t, "updateplan", q); err == nil || !strings.Contains(err.Error(), "different versions") {
		t.Fatal(err)
	}
}

func checked(t *testing.T, f prismFixture, q prismRequest) prismRequest {
	t.Helper()
	result, err := f.run(t, "updates", q)
	if err != nil {
		t.Fatal(err)
	}
	q.Check = result["check"].(string)
	return q
}

// reviewNow checks Alpha and the library, then reviews the named files.
func reviewNow(t *testing.T, f prismFixture, files ...string) (map[string]any, error) {
	t.Helper()
	rev, ids := f.inspect(t)
	q := prismRequest{Instance: "Friends", Revision: rev, Confirm: true, IDs: []string{ids["AlphaR01.jar"], ids["LibrRe01.jar"]}}
	q = checked(t, f, q)
	q.IDs = nil
	for _, file := range files {
		q.IDs = append(q.IDs, ids[file])
	}
	return f.run(t, "updateplan", q)
}

func copyNow(t *testing.T, f prismFixture, review map[string]any, name string) error {
	t.Helper()
	_, err := f.run(t, "updatecopy", prismRequest{Instance: "Friends", Plan: review["plan"].(string), Name: name, Confirm: true})
	return err
}

// refused expects an error and no new instance.
func refused(t *testing.T, f prismFixture, want string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatal("wanted", want, "got", err)
	}
	entries, _ := os.ReadDir(f.root)
	for _, e := range entries {
		if e.IsDir() && e.Name() != "Friends" {
			t.Fatal("left behind", e.Name())
		}
	}
}

func TestFabricRules(t *testing.T) {
	for _, row := range []struct {
		rules, version string
		want           int
	}{
		{`">=2"`, "1.0", -1}, {`">=1.0.0 <2"`, "1.5+build.3", 1}, {`["<1", "1.x"]`, "1.9", 1}, {`"~1.2"`, "1.3", -1},
		{`"^1.2"`, "1.9", 1}, {`"*"`, "3", 1}, {`">=1.0.0-beta"`, "2.0", 0}, {`">=1"`, "mc1.21-0.6", 0},
		{`">=1"`, "2.0-beta", 0}, {`"1.0.0"`, "1.0", 1}, {`[]`, "1", 0}, {`7`, "1", 0}, {`["1.x-pre", "<1"]`, "2", 0},
	} {
		if got := fabricRules(json.RawMessage(row.rules), row.version); got != row.want {
			t.Error(row, got)
		}
	}
}

func TestPrismUpdatesRefuseUnsafeChanges(t *testing.T) {
	alpha := "AlphaR01.jar"
	t.Run("interrupted", func(t *testing.T) {
		f, provider, _ := updateFixture(t)
		review, err := reviewNow(t, f, alpha)
		if err != nil {
			t.Fatal(err)
		}
		old := prismSettingsCopy
		t.Cleanup(func() { prismSettingsCopy = old })
		prismSettingsCopy = func(_ context.Context, root *os.Root, temp string, _ *os.Root) (int, error) {
			for _, name := range []string{"instance.cfg", "mmc-pack.json"} {
				if _, err := root.Lstat(temp + "/" + name); !os.IsNotExist(err) {
					t.Error("already written", name)
				}
			}
			return 0, errors.New("stopped here")
		}
		refused(t, f, "stopped here", copyNow(t, f, review, "Updated"))
		prismSettingsCopy = old
		retry, err := reviewNow(t, f, alpha)
		if err != nil {
			t.Fatal(err)
		}
		if err = copyNow(t, f, retry, "Updated"); err != nil || provider.downloads != 3 {
			t.Fatal("retry should reuse all three verified files", provider.downloads, err)
		}
	})
	t.Run("changed after review", func(t *testing.T) {
		f, _, _ := updateFixture(t)
		review, err := reviewNow(t, f, alpha)
		if err != nil {
			t.Fatal(err)
		}
		putPrism(t, filepath.Join(f.mods, "a.jar"), modArchive(t, "fabric.mod.json", `{"id":"changed"}`))
		refused(t, f, "changed", copyNow(t, f, review, "Updated"))
	})
	t.Run("hard link", func(t *testing.T) {
		f, s, _ := updateFixture(t)
		rev, ids := f.inspect(t)
		q := checked(t, f, prismRequest{Instance: "Friends", Revision: rev, Confirm: true, IDs: []string{ids[alpha]}})
		outside := filepath.Join(t.TempDir(), "outside.jar")
		putPrism(t, outside, s.files["ExtraR01"])
		if err := os.Link(outside, filepath.Join(f.mods, "linked.jar")); err != nil {
			t.Fatal(err)
		}
		if _, err := inspectSources(context.Background(), "Friends"); err == nil || !strings.Contains(err.Error(), "is a link") {
			t.Fatal(err)
		}
		if _, err := f.run(t, "updateplan", q); err == nil {
			t.Fatal("reviewed a linked file")
		}
	})
	t.Run("version rules", func(t *testing.T) {
		for _, rule := range []string{`,"depends":{"friend":">=2"}`, `,"breaks":{"friend":"<2"}`, `,"depends":{"fabricloader":">=0.21"}`} {
			f, s, _ := updateFixture(t)
			putPrism(t, filepath.Join(f.mods, "a.jar"), modArchive(t, "fabric.mod.json", `{"id":"friend","version":"1.0"}`))
			s.publish(t, "ExtraMod", "ExtraR01", "release", 2, "extra", rule)
			review, err := reviewNow(t, f, alpha)
			if err != nil {
				t.Fatal(rule, err)
			}
			refused(t, f, "work with", copyNow(t, f, review, "Updated"))
		}
	})
	t.Run("renamed mod", func(t *testing.T) {
		f, s, _ := updateFixture(t)
		s.publish(t, "AlphaMod", "AlphaR02", "release", 5, "renamed")
		s.depend("AlphaR02", [2]string{"LibrMod1", "LibrRe02"})
		review, err := reviewNow(t, f, alpha)
		if err != nil {
			t.Fatal(err)
		}
		refused(t, f, "different mod", copyNow(t, f, review, "Updated"))
	})
	t.Run("two files of a project", func(t *testing.T) {
		f, s, _ := updateFixture(t)
		s.publish(t, "AlphaMod", "AlphaR00", "release", 1, "alphaold")
		putPrism(t, filepath.Join(f.mods, "AlphaR00.jar"), s.files["AlphaR00"])
		rev, ids := f.inspect(t)
		q := checked(t, f, prismRequest{Instance: "Friends", Revision: rev, Confirm: true, IDs: []string{ids[alpha], ids["AlphaR00.jar"]}})
		q.IDs = []string{ids[alpha]}
		_, err := f.run(t, "updateplan", q)
		refused(t, f, "Two installed files", err)
	})
	t.Run("locked", func(t *testing.T) {
		f, s, _ := updateFixture(t)
		putPrism(t, filepath.Join(f.mods, ".index", "lib.pw.toml"), []byte(fmt.Sprintf(
			"filename = \"LibrRe01.jar\"\nx-prismlauncher-lock-update = true\n[download]\nhash-format = \"sha512\"\nhash = \"%x\"\n",
			sha512.Sum512(s.files["LibrRe01"]))))
		_, err := reviewNow(t, f, alpha)
		refused(t, f, "locked in Prism", err)
		_, err = reviewNow(t, f, "LibrRe01.jar")
		refused(t, f, "available updates", err)
	})
	t.Run("obsolete requirement", func(t *testing.T) {
		f, s, _ := updateFixture(t)
		s.publish(t, "GoneMod1", "GoneRe01", "release", 1, "gone")
		s.depend("LibrRe03", [2]string{"GoneMod1", "GoneRe01"})
		s.depend("AlphaR02", [2]string{"LibrMod1", "LibrRe02"})
		review, err := reviewNow(t, f, alpha, "LibrRe01.jar")
		if err != nil || len(review["mods"].([]any)) != 2 {
			t.Fatal(review, err)
		}
	})
	t.Run("wrong kind of approval", func(t *testing.T) {
		f, _, _ := updateFixture(t)
		review, err := reviewNow(t, f, alpha)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(sourceRequest{Instance: "Friends", Plan: review["plan"].(string), Name: "Added", Confirm: true})
		_, err = (&app{home: t.TempDir()}).sources("add", string(body))
		refused(t, f, "expired", err)
	})
}

func TestPrismUpdatesOptionalPacks(t *testing.T) {
	f, _, _ := updateFixture(t)
	game := filepath.Dir(f.mods)
	resources := filepath.Join(game, "resourcepacks")
	putPrism(t, filepath.Join(resources, "Day.ZIP"), []byte("pack"))
	putPrism(t, filepath.Join(resources, "Night.zip.disabled"), []byte("hidden"))
	putPrism(t, filepath.Join(game, "shaderpacks", "Light.zip"), []byte("shader"))
	if err := os.Link(filepath.Join(game, "options.txt"), filepath.Join(resources, "link.zip")); err != nil {
		t.Fatal(err)
	}
	review, err := reviewNow(t, f, "AlphaR01.jar")
	if err != nil {
		t.Fatal(err)
	}
	summary := review["packs"].(map[string]any)["resources"].(map[string]any)
	if summary["count"] != float64(1) || summary["size"] != float64(4) || summary["skipped"] != float64(2) {
		t.Fatal(summary)
	}
	putPrism(t, filepath.Join(resources, "Late.zip"), []byte("new"))
	before := tree(t, filepath.Dir(game))
	q := prismRequest{Instance: "Friends", Plan: review["plan"].(string), Name: "Updated", Confirm: true, Resources: true}
	made, err := f.run(t, "updatecopy", q)
	if err != nil || made["copiedPacks"] != float64(1) {
		t.Fatal(made, err)
	}
	copy := filepath.Join(f.root, "Updated", "minecraft")
	if names := modNames(t, filepath.Join(copy, "resourcepacks")); names != "Day.ZIP" {
		t.Fatal(names)
	}
	if prismExists(filepath.Join(copy, "shaderpacks")) || !maps.Equal(tree(t, filepath.Dir(game)), before) {
		t.Fatal("unexpected changes")
	}
}

func TestPrismUpdatesChangedPack(t *testing.T) {
	f, _, _ := updateFixture(t)
	file := filepath.Join(filepath.Dir(f.mods), "shaderpacks", "Light.zip")
	putPrism(t, file, []byte("shader"))
	review, err := reviewNow(t, f, "AlphaR01.jar")
	if err != nil {
		t.Fatal(err)
	}
	putPrism(t, file, []byte("changed"))
	_, err = f.run(t, "updatecopy", prismRequest{Instance: "Friends", Plan: review["plan"].(string), Name: "Changed", Confirm: true, Shaders: true})
	refused(t, f, "changed", err)
}

func TestPrismUpdatesOptionalMemory(t *testing.T) {
	f, _, _ := updateFixture(t)
	const memory = "OverrideMemory=true\nMinMemAlloc=512\nMaxMemAlloc=6144\n"
	putPrism(t, filepath.Join(f.instance, "instance.cfg"), []byte("[General]\nname=Friends\n"+memory+"JvmArgs=-Dsecret\nPreLaunchCommand=private\n"))
	before := tree(t, f.instance)
	for name, selected := range map[string]bool{"Default": false, "Updated": true} {
		review, err := reviewNow(t, f, "AlphaR01.jar")
		if err != nil {
			t.Fatal(err)
		}
		m := review["memory"].(map[string]any)
		if m["minimum"] != float64(512) || m["maximum"] != float64(6144) {
			t.Fatal(m)
		}
		_, err = f.run(t, "updatecopy", prismRequest{Instance: "Friends", Plan: review["plan"].(string), Name: name, Confirm: true, CopyMemory: selected})
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := os.ReadFile(filepath.Join(f.root, name, "instance.cfg"))
		if err != nil || strings.Contains(string(cfg), memory) != selected || strings.Contains(string(cfg), "secret") || strings.Contains(string(cfg), "private") {
			t.Fatal(string(cfg), err)
		}
	}
	if !maps.Equal(before, tree(t, f.instance)) {
		t.Fatal("changed source")
	}
}
