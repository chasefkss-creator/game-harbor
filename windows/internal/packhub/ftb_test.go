package packhub

import (
	"context"
	"crypto/sha1"
	"fmt"
	"strings"
	"testing"
)

// Trimmed from real api.modpacks.ch responses for FTB StoneBlock 3.
const (
	ftbTestPack = `{"synopsis":"In a world surrounded by stone","status":"success","provider":"modpacks.ch","private":false,
	 "id":100,"name":"FTB StoneBlock 3","type":"release","authors":[{"id":8,"name":"FTB Team","type":"team"}],
	 "versions":[
	  {"id":2275,"name":"1.0.0","type":"beta","updated":1667330107,"private":false,"targets":[
	   {"version":"40.1.84","name":"forge","type":"modloader"},{"version":"1.18.2","name":"minecraft","type":"game"},{"version":"17.0.2+8","name":"java","type":"runtime"}]},
	  {"id":9,"name":"hidden","type":"release","updated":1799999999,"private":true,"targets":[]},
	  {"id":12632,"name":"1.11.1","type":"release","updated":1731616290,"private":false,"targets":[
	   {"version":"40.2.14","name":"forge","type":"modloader"},{"version":"1.18.2","name":"minecraft","type":"game"}]}]}`
	ftbTestTargets = `"status":"success","parent":100,"id":12632,"targets":[
	  {"version":"40.2.14","id":9459,"name":"forge","type":"modloader","updated":0},
	  {"version":"1.18.2","id":637,"name":"minecraft","type":"game","updated":1650460275},
	  {"version":"17.0.2+8","id":638,"name":"java","type":"runtime","updated":1650460275}]`
	ftbTestConfig = `{"version":"10","path":"./config/Advancedperipherals","url":"https://dist.modpacks.ch/modpacks/10/FTB%20Plexiglass%20Mountain-1.2.0/config/Advancedperipherals/dfdee83f2eb33c9c5c6f99aef986a6ca0a2f8d02",
	  "mirrors":[],"sha1":"dfdee83f2eb33c9c5c6f99aef986a6ca0a2f8d02","size":388,"tags":[],"clientonly":false,"serveronly":false,"optional":false,"id":308586,"name":"general.toml","type":"config"}`
	ftbTestMod = `{"version":"unknown","path":"./mods","url":"https://edge.forgecdn.net/files/4684/137/AdvancedPeripherals-1.18.2-0.7.31r.jar",
	  "mirrors":[],"sha1":"7a3abf64867b90007f5b7ca7f7c4530547599353","size":854834,"clientonly":true,"serveronly":false,"optional":true,
	  "curseforge":{"project":"431725","file":"4684137"},"id":327223,"name":"AdvancedPeripherals-1.18.2-0.7.31r.jar","type":"mod"}`
	ftbTestServer = `{"path":"./","url":"https://dist.modpacks.ch/server","sha1":"","size":1,"serveronly":true,"name":"start.sh","type":"script"}`
	ftbTestCurse  = `{"path":"./mods","url":"","sha1":"9e021431d4309a2fc29b60f3c0ab7c9b9e1d17e2","size":201633,"curseforge":{"project":610632,"file":4489732},"name":"botanics.jar","type":"mod"}`
)

func ftbTestRoutes(files ...string) adapterRoutes {
	return adapterRoutes{
		ftbBase + "100":       ftbTestPack,
		ftbBase + "100/12632": "{" + ftbTestTargets + `,"files":[` + strings.Join(files, ",") + "]}",
	}
}

func TestFTBSearch(t *testing.T) {
	routes := ftbTestRoutes()
	routes[ftbBase+"popular/installs/24"] = `{"packs":[100,101],"status":"success"}`
	routes[ftbBase+"search/24?term=stone+block"] = `{"packs":[100],"status":"success"}`
	routes[ftbBase+"search/24?term=none"] = `{"packs":[],"status":"success"}`
	routes[ftbBase+"all"] = `{"packs":[101,100],"total":2,"limit":0,"status":"success"}`
	// "stoneblock" has no search route, so it uses the full list.
	for query, want := range map[string]int{"": 1, " stone block ": 1, "100": 1, "none": 0, "stoneblock": 1, "unrelated": 0} {
		packs, err := FTB(routes.client()).Search(context.Background(), query)
		if err != nil || len(packs) != want {
			t.Fatalf("search %q: %+v %v", query, packs, err)
		}
		if want == 1 && packs[0] != (Pack{ID: "100", Name: "FTB StoneBlock 3", Description: "In a world surrounded by stone", Author: "FTB Team"}) {
			t.Fatalf("search %q: %+v", query, packs[0])
		}
	}
	if _, err := FTB(adapterRoutes{}.client()).Search(context.Background(), "x"); err == nil {
		t.Fatal("outage was reported as no results")
	}
}

func TestFTBVersions(t *testing.T) {
	versions, err := FTB(ftbTestRoutes().client()).Versions(context.Background(), "100")
	if err != nil || len(versions) != 2 {
		t.Fatalf("versions: %+v %v", versions, err)
	}
	if versions[0] != (Version{ID: "12632", Name: "1.11.1", Game: "1.18.2", Loader: "forge"}) || versions[1].Name != "1.0.0 (beta)" {
		t.Fatalf("versions: %+v", versions)
	}
	if _, err := FTB(ftbTestRoutes().client()).Versions(context.Background(), "../100"); err == nil {
		t.Fatal("unsafe ID was accepted")
	}
}

func TestFTBResolve(t *testing.T) {
	plan, err := FTB(ftbTestRoutes(ftbTestConfig, ftbTestMod, ftbTestServer, ftbTestCurse).client()).Resolve(context.Background(), "100", "12632")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Name != "FTB StoneBlock 3" || plan.Game != "1.18.2" || plan.Loader != "forge" || plan.LoaderVersion != "40.2.14" || len(plan.Files) != 3 {
		t.Fatalf("plan: %+v", plan)
	}
	if f := adapterFind(t, plan, "config/Advancedperipherals/general.toml"); f.Size != 388 || f.Hash != "dfdee83f2eb33c9c5c6f99aef986a6ca0a2f8d02" || !strings.Contains(f.URL, "FTB%20Plexiglass%20Mountain") {
		t.Errorf("config: %+v", f)
	}
	if f := adapterFind(t, plan, "mods/AdvancedPeripherals-1.18.2-0.7.31r.jar"); !f.Optional || f.Manual != "" || !strings.HasPrefix(f.URL, "https://edge.forgecdn.net/") {
		t.Errorf("mod: %+v", f)
	}
	if f := adapterFind(t, plan, "mods/botanics.jar"); f.URL != "" || f.Manual != "https://www.curseforge.com/projects/610632" || f.Hash == "" {
		t.Errorf("CurseForge file without a key: %+v", f)
	}
}

func TestFTBCurseForgeLookup(t *testing.T) {
	api := ftbCFBase + "610632"
	for _, tc := range []struct{ name, file, project, url, manual string }{
		{"allowed", `{"data":{"downloadUrl":"https://edge.forgecdn.net/files/4489/732/b.jar"}}`, "", "https://edge.forgecdn.net/files/4489/732/b.jar", ""},
		{"blocked", `{"data":{"downloadUrl":null}}`, `{"data":{"links":{"websiteUrl":"https://www.curseforge.com/minecraft/mc-mods/botanics"}}}`, "", "https://www.curseforge.com/minecraft/mc-mods/botanics/files/4489732"},
		{"failed", "", "", "", "https://www.curseforge.com/projects/610632"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			routes := ftbTestRoutes(ftbTestCurse)
			if tc.file != "" {
				routes[api+"/files/4489732"] = tc.file
			}
			if tc.project != "" {
				routes[api] = tc.project
			}
			c := routes.client()
			c.Key = "test"
			plan, err := FTB(c).Resolve(context.Background(), "100", "12632")
			if err != nil {
				t.Fatal(err)
			}
			if f := adapterFind(t, plan, "mods/botanics.jar"); f.URL != tc.url || f.Manual != tc.manual {
				t.Fatalf("got %+v", f)
			}
		})
	}
}

func TestFTBOverridesArchive(t *testing.T) {
	blob := adapterZip(t, "manifest.json", "{}", "overrides/config/a.cfg", "a")
	entry := fmt.Sprintf(`{"path":"./","name":"overrides.zip","type":"cf-extract","url":"https://dist.modpacks.ch/o.zip","sha1":"%x"}`, sha1.Sum([]byte(blob)))
	routes := ftbTestRoutes(entry)
	routes["https://dist.modpacks.ch/o.zip"] = blob
	plan, err := FTB(routes.client()).Resolve(context.Background(), "100", "12632")
	if err != nil || len(plan.Files) != 1 || string(adapterFind(t, plan, "config/a.cfg").Data) != "a" {
		t.Fatalf("plan: %+v %v", plan, err)
	}
}

func TestFTBRejectsBadManifests(t *testing.T) {
	for name, body := range map[string]string{
		"status":    `{"status":"error","message":"Modpack not found"}`,
		"parent":    `{"parent":7,"targets":[{"name":"minecraft","type":"game","version":"1.18.2"}]}`,
		"game":      `{"parent":100,"targets":[]}`,
		"loader":    `{"targets":[{"name":"minecraft","type":"game","version":"1.18.2"},{"name":"rift","type":"modloader","version":"1"}]}`,
		"traversal": "{" + ftbTestTargets + `,"files":[{"path":"../../","name":"a.jar","url":"https://dist.modpacks.ch/a"}]}`,
		"source":    "{" + ftbTestTargets + `,"files":[{"path":"./mods","name":"a.jar","url":""}]}`,
	} {
		routes := ftbTestRoutes()
		routes[ftbBase+"100/12632"] = body
		if _, err := FTB(routes.client()).Resolve(context.Background(), "100", "12632"); err == nil {
			t.Errorf("%s: bad manifest was accepted", name)
		}
	}
}
