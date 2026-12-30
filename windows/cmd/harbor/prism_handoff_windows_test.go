package main

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestPrismHandoff(t *testing.T) {
	f := newPrismFixture(t)
	var starts [][]string
	prismStart = func(args ...string) (func() error, error) { starts = append(starts, args); return nil, nil }
	for _, q := range []prismRequest{{Instance: "Friends"}, {Confirm: true, Slug: "foo?bad"}, {Confirm: true, Project: "123", Release: "--launch"}, {Confirm: true, File: "../new.jar"}, {Confirm: true, Instance: "--launch"}} {
		if _, e := f.run(t, "handoff", q); e == nil {
			t.Fatal("accepted invalid request", q)
		}
	}
	if len(starts) != 0 {
		t.Fatal("unexpected start")
	}
	check := func(q prismRequest, args ...string) {
		t.Helper()
		q.Confirm = true
		if _, e := f.run(t, "handoff", q); e != nil {
			t.Fatal(e)
		}
		if len(starts) != 1 || !slices.Equal(starts[0], args) {
			t.Fatal(starts)
		}
		starts = nil
	}
	check(prismRequest{Instance: "Friends"}, "--show", "Friends")
	check(prismRequest{Slug: "test-pack"}, "--import", "modrinth://modpack/test-pack")
	check(prismRequest{Project: "123", Release: "456"}, "--import", "curseforge://install?addonId=123&fileId=456")
	path := filepath.Join(f.downloads, "New Pack.zip")
	putPrism(t, path, []byte("zip"))
	data, e := f.run(t, "imports", prismRequest{})
	if e != nil {
		t.Fatal(e)
	}
	var id string
	for _, v := range data["files"].([]any) {
		file := v.(map[string]any)
		if file["file"] == "New Pack.zip" {
			id = file["id"].(string)
		}
	}
	if id == "" {
		t.Fatal(data)
	}
	check(prismRequest{File: id}, "--import", path)
	putPrism(t, path, []byte("different"))
	if _, e := f.run(t, "handoff", prismRequest{File: id, Confirm: true}); e == nil || len(starts) != 0 {
		t.Fatal("changed import")
	}
}

func TestPrismLibraryChangedBeforeLaunch(t *testing.T) {
	f := newPrismFixture(t)
	rev, _ := f.inspect(t)
	cfg := filepath.Join(filepath.Dir(f.root), "prismlauncher.cfg")
	prismBusy = func(string) error { putPrism(t, cfg, []byte("InstanceDir=Elsewhere\n")); return nil }
	if _, err := f.run(t, "launch", prismRequest{Instance: "Friends", Revision: rev, Confirm: true}); err == nil {
		t.Fatal("launched another library")
	}
	putPrism(t, cfg, make([]byte, 2<<20))
	if _, err := prismInstances(); err == nil {
		t.Fatal("silently selected default with unreadable settings")
	}
}
