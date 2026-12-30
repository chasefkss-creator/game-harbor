package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func (f prismFixture) fileRow(t *testing.T, section string) map[string]any {
	t.Helper()
	data, err := f.run(t, "files", prismRequest{Instance: "Friends", Section: section})
	if err != nil || len(data["files"].([]any)) != 1 {
		t.Fatal(data, err)
	}
	return data["files"].([]any)[0].(map[string]any)
}

func TestPrismPackFiles(t *testing.T) {
	f := newPrismFixture(t)
	revision, _ := f.inspect(t)
	off, on := false, true
	for section, dir := range map[string]string{"resources": "resourcepacks", "shaders": "shaderpacks"} {
		pack := filepath.Join(f.instance, "minecraft", dir, "Evening.zip")
		hidden := pack + ".disabled"
		putPrism(t, pack, []byte("original"))
		putPrism(t, pack+".txt", []byte("private"))
		q := prismRequest{Instance: "Friends", Revision: revision, Section: section, Enabled: &off, File: f.fileRow(t, section)["id"].(string)}
		if _, err := f.run(t, "pack", q); err == nil {
			t.Fatal("missing confirmation")
		}
		q.Confirm = true
		check := func(invalid prismRequest) {
			if _, err := f.run(t, "pack", invalid); err == nil || !prismExists(pack) {
				t.Fatal("invalid change", invalid)
			}
		}
		bad := q
		bad.File = "Evening.zip"
		check(bad)
		bad = q
		bad.Section = "worlds"
		check(bad)
		bad = q
		bad.Revision = "old"
		check(bad)
		calls := 0
		prismBusy = func(string) error {
			calls++
			if calls > 1 {
				return errors.New("busy")
			}
			return nil
		}
		check(q)
		prismBusy = func(string) error { return nil }
		putPrism(t, hidden, []byte("keep"))
		check(q)
		if got, err := os.ReadFile(hidden); err != nil || string(got) != "keep" {
			t.Fatal("overwrote existing pack")
		}
		if err := os.Remove(hidden); err != nil {
			t.Fatal(err)
		}
		result, err := f.run(t, "pack", q)
		if err != nil || prismExists(pack) || f.fileRow(t, section)["enabled"] != false {
			t.Fatal(result, err)
		}
		saved := filepath.Join(f.app.home, "prism-backups", "Friends", result["backup"].(string), "Evening.zip")
		if raw, err := os.ReadFile(saved); err != nil || string(raw) != "original" {
			t.Fatal("backup", err)
		}
		q.Enabled = &on
		q.File = f.fileRow(t, section)["id"].(string)
		putPrism(t, hidden, []byte("changed later"))
		if _, err := f.run(t, "pack", q); err == nil {
			t.Fatal("stale file")
		}
		q.File = f.fileRow(t, section)["id"].(string)
		if _, err := f.run(t, "pack", q); err != nil || !prismExists(pack) {
			t.Fatal(err)
		}
	}
}

func TestPrismLocalLibrary(t *testing.T) {
	f := newPrismFixture(t)
	game := filepath.Join(f.instance, ".minecraft")
	if err := os.Rename(filepath.Dir(f.mods), game); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(f.instance, "instance.cfg")
	putPrism(t, cfg, []byte("[General]\n; keep me\niconKey=Sunset\nlastLaunchTime=1700000000123\ntotalTimePlayed=3723\nOther=private\n"))
	data, err := f.run(t, "list", prismRequest{})
	if err != nil {
		t.Fatal(err)
	}
	profile := data["profiles"].([]any)[0].(map[string]any)
	raw, _ := json.Marshal(profile)
	if bytes.Contains(raw, []byte("private")) || profile["lastPlayed"] != float64(1700000000123) || profile["playTime"] != float64(3723) {
		t.Fatal(profile)
	}
	putPrism(t, filepath.Join(game, "saves", "Hills", "level.dat"), []byte("private"))
	putPrism(t, filepath.Join(game, "saves", "Other", "level.dat_old"), []byte("old"))
	if f.fileRow(t, "worlds")["name"] != "Hills" {
		t.Fatal("world list")
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 12, 12))); err != nil {
		t.Fatal(err)
	}
	shot := filepath.Join(game, "screenshots", "Sky.png")
	putPrism(t, shot, picture.Bytes())
	putPrism(t, filepath.Join(filepath.Dir(f.root), "icons", "Sunset.png"), picture.Bytes())
	other := filepath.Join(game, "screenshots", "Other.png")
	putPrism(t, other, picture.Bytes())
	if err := os.Link(other, other+".png"); err != nil {
		t.Fatal(err)
	}
	id := f.fileRow(t, "screenshots")["id"].(string)
	for _, op := range []string{"picture", "icon"} {
		q := prismRequest{Instance: "Friends"}
		if op == "picture" {
			q.File = id
		}
		result, err := f.run(t, op, q)
		if err != nil || result["png"] != base64.StdEncoding.EncodeToString(picture.Bytes()) {
			t.Fatal(op, result, err)
		}
	}
	putPrism(t, shot, []byte("changed"))
	for _, file := range []string{id, "Sky.png", "..\\other"} {
		if _, err := f.run(t, "picture", prismRequest{Instance: "Friends", File: file}); err == nil {
			t.Fatal(file)
		}
	}
	for _, section := range []string{"..", "logs", "minecraft", "C:\\folder"} {
		if _, err := f.run(t, "files", prismRequest{Instance: "Friends", Section: section}); err == nil {
			t.Fatal(section)
		}
	}
}
