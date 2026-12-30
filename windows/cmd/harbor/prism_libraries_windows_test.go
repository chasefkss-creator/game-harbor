package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrismReadOnlyLibraries(t *testing.T) {
	f := newPrismFixture(t)
	base := filepath.Dir(f.root)
	cfg := filepath.Join(base, "prismlauncher.cfg")
	putPrism(t, cfg, []byte(`AdditionalInstanceDirs=["extra","missing"]`))
	putPrism(t, filepath.Join(base, "instgroups.json"), []byte(`{"formatVersion":"1","groups":{"Test":{"instances":["Friends","Other"]}}}`))
	for _, name := range []string{"Friends", "Other"} {
		dir := filepath.Join(base, "extra", name)
		putPrism(t, filepath.Join(dir, "instance.cfg"), []byte("[General]\nname=Hills\nnotes=Keep private\n"))
		putPrism(t, filepath.Join(dir, "mmc-pack.json"), []byte(`{"components":[{"uid":"net.minecraft","version":"26.3"}]}`))
	}
	putPrism(t, filepath.Join(f.root, "Other", "readme.txt"), []byte("unrelated"))
	data, err := prismProfiles()
	if err != nil {
		t.Fatal(err)
	}
	list := data.(map[string]any)
	libraries := enrichPrismLibrary(list)
	if len(libraries) != 2 || libraries[1].Available || len(libraries[0].Profiles) != 2 {
		t.Fatal(libraries)
	}
	if p := list["profiles"].([]prismProfile); len(p) != 1 || p[0].Group != "Test" {
		t.Fatal(p)
	}
	twin, other := libraries[0].Profiles[0], libraries[0].Profiles[1]
	if !twin.Shadowed || twin.Ref != "" || other.Group != "Test" || !other.HasNotes {
		t.Fatal(libraries)
	}
	if raw, _ := json.Marshal(list); strings.Contains(string(raw), "Keep private") {
		t.Fatal("notes leaked")
	}
	if id, e := resolvePrismLibrary(other.Ref); e != nil || id != "Other" {
		t.Fatal(id, e)
	}
	root, err := openPrismDir(f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if !errors.Is(prismCopyNameFree(root, "Other"), errPrismTaken) {
		t.Fatal("copy would shadow a profile")
	}
	putPrism(t, cfg, []byte("InstanceDir=extra"))
	if _, e := resolvePrismLibrary(other.Ref); e == nil {
		t.Fatal("stale library reference")
	}
}
