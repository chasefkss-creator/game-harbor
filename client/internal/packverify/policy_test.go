package packverify

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLoaderPins(t *testing.T) {
	for id, p := range reviewed {
		project, release, _ := strings.Cut(id, "/")
		code := strings.Join([]string{"GH1", project, release, p.game, p.version, p.digest}, ".")
		c, e := Parse(code)
		if e != nil {
			t.Fatal(e)
		}
		for _, dep := range []map[string]string{
			{"minecraft": p.game, "fabric-loader": p.version},
			{"minecraft": p.game, p.family: "0.20.1"},
			{"minecraft": "26.3", p.family: p.version},
			{"minecraft": p.game, p.family: p.version, "fabric-loader": "0.20.1"},
		} {
			raw, _ := json.Marshal(Manifest{Format: 1, Game: "minecraft", Dependencies: dep, Files: []Entry{}})
			if _, e := c.Index(raw, new(Prepared), true); e == nil {
				t.Fatal("accepted incompatible manifest", dep)
			}
		}
		if os.Getenv("HARBOR_PACKCHECK_LIVE") != "1" {
			continue
		}
		_, got, e := c.Check(&http.Client{Timeout: 30 * time.Second})
		if p.game == "1.16.5" {
			if e != ManualImport {
				t.Fatalf("Crazy Craft guests must import the exact archive, got %v", e)
			}
			continue
		}
		if e != nil {
			t.Fatal(e)
		}
		if got.Loader != p.family || got.LoaderVersion != p.version || got.Digest != p.digest {
			t.Fatal("incorrect loader", id)
		}
		if p.family == "forge" && (len(got.Files) != 80 || len(got.Skipped) != 6 || len(got.Incompatible) != 2) {
			t.Fatal("Forge omission mismatch")
		}
		if p.family == "neoforge" && (len(got.Files) != 23 || got.Omissions() != "") {
			t.Fatal("NeoForge omission mismatch")
		}
	}
}
