package social

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProfileChoices(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"Test profile", "-wrong", "Mismatch"} {
		root := filepath.Join(dir, id)
		if e := os.Mkdir(root, 0700); e != nil {
			t.Fatal(e)
		}
		ver := "26.3"
		if id == "Mismatch" {
			ver = "1.21.4"
		}
		if e := os.WriteFile(filepath.Join(root, "instance.cfg"), []byte("ManagedPackVersionName=FO 15"), 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(root, "mmc-pack.json"), []byte(`{"components":[{"uid":"net.minecraft","version":"`+ver+`"}]}`), 0600); e != nil {
			t.Fatal(e)
		}
	}
	got := matchingProfiles(dir, profileTarget{game: "26.3", loader: "vanilla"})
	if len(got) != 1 || got[0].ID != "Test profile" || got[0].Pack != "FO 15" {
		t.Fatal(got)
	}
	if (&Client{}).playLocal(Request{Op: "play", Room: Room{Address: "127.0.0.1:1234"}}, &Screen{}) == nil {
		t.Fatal("arbitrary endpoint")
	}
}
