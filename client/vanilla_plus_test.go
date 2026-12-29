package main

import (
	"gameharbor.local/pack-helper/internal/packverify"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestVanillaPlusSettings(t *testing.T) {
	m := fixture()
	m.Dependencies = map[string]string{"minecraft": "26.4.1", "fabric-loader": "0.20.1"}
	c := packverify.Invitation{Project: "kUSmramu", Release: "6aL9CY00", Minecraft: "26.4.1", LoaderVersion: "0.20.1"}
	for _, path := range []string{"mods/voicechat.jar.disabled", "shaderpacks/§lE-LITE shaders.zip", "resourcepacks/Theone's textures & icons.zip"} {
		file := m.Files[0]
		file.Path = path
		file.Env = map[string]string{"client": "required", "server": "required"}
		file.Downloads = []string{"https://cdn.modrinth.com/data/aaaaaaaa/versions/bbbbbbbb/" + url.PathEscape(strings.TrimSuffix(strings.Split(path, "/")[1], ".disabled"))}
		m.Files = append(m.Files, file)
	}
	options := []string{"overrides/shaderpacks/§lE-LITE shaders.zip.txt", "overrides/data/fabric_default_resource_packs.json", "overrides/data/serilum/cache/config/mod_toggles.json", "overrides/config/punchy_moves/tutorial_seen_v1", "overrides/config/respackopts/_respackopts.conf"}
	prepared, err := c.Normalize(pack(t, m, options...))
	if err != nil {
		t.Fatal(err)
	}
	got, files := entries(t, prepared.Data)
	if !reflect.DeepEqual(got.Files, m.Files) || len(files) != len(options) {
		t.Fatal("changed publisher destinations or metadata")
	}
	for _, name := range options {
		if string(files[name]) != "{}" {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"overrides/config/scripts/unsafe.conf", "overrides/data/unrelated.json", "overrides/shaderpacks/preset.zip", "overrides/shaderpacks/extra/settings.zip.txt", "overrides/config/punchy_moves/tutorial_seen_v1.exe", "overrides/shaderpacks/../bad.zip.txt"} {
		if _, e := c.Normalize(pack(t, m, name)); e == nil {
			t.Error("accepted", name)
		}
	}
	for _, name := range []string{"mods/unsafe.exe.disabled", "mods/Test.jar.disabled", "mods/test.jar.disabled.jar.disabled.exe", "resourcepacks/test.zip.disabled"} {
		m.Files[1].Path = name
		if _, e := c.Normalize(pack(t, m)); e == nil {
			t.Error("accepted", name)
		}
	}
}

// Opt-in only. Fetch the pinned public manifests in memory, never run Prism
// or fetch any of the mod, resource-pack or shader downloads listed in them.
func TestPublishedVanillaPlus(t *testing.T) {
	if os.Getenv("HARBOR_VANILLA_PLUS_CHECK") != "1" {
		t.Skip("public Modrinth check disabled")
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, v := range []struct {
		id, digest      string
		count, disabled int
	}{
		{"6aL9CY00", "bd26a4cfbf352346c991b6b624e41e488924f545ad114cf0e0abf5de93281777dddb387ddbe5caa77e916c1b08858566f199b40976addf974f97dc5a4bd128f4", 170, 3},
		{"NVdsfVN8", "ca07c38cfbd9d32ecad21f667daef8c443a9cef77480716c63717cac859217f394993548e5495b4b92fb68765333daa1298d98626e66d5c012b889c52164f6a3", 156, 1},
	} {
		c, e := packverify.Parse("GH1.kUSmramu." + v.id + ".26.4.1.0.20.1." + v.digest)
		if e != nil {
			t.Fatal(e)
		}
		_, p, e := c.Check(client)
		if e != nil {
			t.Fatal(v.id, e)
		}
		m, overrides := entries(t, p.Data)
		disabled := 0
		for _, f := range m.Files {
			if strings.HasSuffix(f.Path, ".jar.disabled") {
				disabled++
			}
		}
		if len(m.Files) != v.count || disabled != v.disabled || len(p.Skipped) > 0 {
			t.Fatal("missing entries", v.id)
		}
		t.Log(v.id, len(m.Files), "downloads,", disabled, "disabled,", len(overrides), "text settings")
	}
}

func TestFOPreview(t *testing.T) {
	c := packverify.Invitation{Project: "1KVo5zza", Release: "WeBjFcra", Minecraft: "26.4.1", LoaderVersion: "0.20.1", Digest: "cc00d1f19c807dcdcc8601e453d7efab1445a2c7c6450cd2239a3e64bab182d26f091ca7afa5bf40291dfbc757b7c4012873aeb01776c34c109b4f422822cfc3"}
	const extra = "overrides/config/crash_assistant/scripts/log_analysis/blame-mods.jexl"
	other := c
	other.Project = "other123"
	if !c.SkipExtra(extra) || c.SkipExtra(extra+".txt") || other.SkipExtra(extra) {
		t.Fatal("unreviewed omission")
	}
	if os.Getenv("HARBOR_VANILLA_PLUS_CHECK") != "1" {
		return
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	_, p, err := c.Check(client)
	if err != nil {
		t.Fatal(err)
	}
	m, options := entries(t, p.Data)
	if len(m.Files) != 45 || len(options) != 58 || len(p.Skipped) != 3 {
		t.Fatal(len(m.Files), len(options), p.Skipped)
	}
}

func TestInvitePreview18(t *testing.T) {
	if os.Getenv("HARBOR_VANILLA_PLUS_CHECK") != "1" {
		t.Skip()
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, code := range []string{
		"GH1.1ocGzRHv.IFYAmjXO.26.3.0.19.5.0c75b9c58bf876ca4d4e012494ef00c511bc61cfc490a3f032fa75004db1a87c74fa82d734db8b452df53fa1977f4aa82e773263db3894b98d8820d723643190",
		"GH1.BYN9yKrV.piNn0bLC.26.4.1.0.20.1.5922e3d9278c5045360573a7cbc7931d8e481c38925a0c6c8abe099b97e49025a16de3d7275553d78d6ab6eeda9dff6c5573f6506efbf17ebd6f32bee0b744a9",
	} {
		c, err := packverify.Parse(code)
		if err != nil {
			t.Fatal(err)
		}
		title, p, err := c.Check(client)
		if err != nil {
			t.Error(c.Project, err)
			continue
		}
		m, settings := entries(t, p.Data)
		t.Log(title, len(m.Files), len(settings), len(p.Skipped))
		if len(m.Files) == 0 || c.Project == "1ocGzRHv" && !strings.Contains(p.Omissions(), "credits.txt") {
			t.Error("missing files or disclosure")
		}
	}
}
