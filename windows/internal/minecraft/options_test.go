package minecraft

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfileRoundTrip(t *testing.T) {
	root := t.TempDir()
	o := Defaults()
	o.Mode = "flat"
	o.Hours = 2
	o.View = 12
	o.Monsters = false
	o.Seed = "New family"
	p := Profile{"Family", Vanilla(Version), o}
	if err := SaveProfile(root, p, false); err != nil {
		t.Fatal(err)
	}
	p.Name = "family"
	p.Options.Simulation = 8
	if err := SaveProfile(root, p, false); err != nil {
		t.Fatal(err)
	}
	list, err := Profiles(root)
	if err != nil || len(list) != 1 || list[0].Options != p.Options || list[0].Pack.Game != Version {
		t.Fatal(list, err)
	}
	if err = SaveProfile(root, p, true); err != nil {
		t.Fatal(err)
	}
	if list, err = Profiles(root); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	w, err := CreateConfigured(root, "Sample", p.Pack, o)
	if err != nil {
		t.Fatal(err)
	}
	dir := w.directory(root)
	if err = os.Mkdir(filepath.Join(dir, "world"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "world", "level.dat"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	w.Anyone = true
	c, err := CopyWorld(root, w, "Second")
	if err != nil || c.Anyone || c.ID == w.ID || !c.Generated(root) || c.Settings(root) != o {
		t.Fatal(c, err)
	}
	worlds, err := Library(root)
	if err != nil || len(worlds) != 2 || worlds[0].Settings(root) != o {
		t.Fatal(worlds, err)
	}
	w.Options = nil
	if err = os.WriteFile(filepath.Join(dir, "server.properties"), []byte(o.properties()), 0600); err != nil {
		t.Fatal(err)
	}
	o.Hours = 0
	if got := w.Settings(root); got != o {
		t.Fatal(got)
	}
}
func TestOptionsValidationAndRules(t *testing.T) {
	o := Defaults()
	if strings.Contains(o.commands("1.21.8"), "gamerule") || !strings.Contains(o.commands("1.21.9"), "spawnMonsters") || !strings.Contains(o.commands("1.21.11"), "minecraft:spawn_monsters") {
		t.Fatal("wrong gamerule")
	}
	o.Seed = "a\nonline-mode=false"
	if o.Validate() == nil {
		t.Fatal("accepted seed injection")
	}
	o = Defaults()
	o.RAM = 0
	if o.Validate() == nil {
		t.Fatal("accepted invalid memory")
	}
}
