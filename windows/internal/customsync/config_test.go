package customsync

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestConfigSelectionAndGuestPolicy(t *testing.T) {
	lab := newProfileLab(t)
	lab.add("AANobbMI", "optional", lab.profile)
	lab.add("mOgUt4GM", "required", lab.server, lab.profile)
	cfg := filepath.Join(filepath.Dir(lab.profile), "config")
	scanWrite(t, cfg, "modmenu.json", []byte(`{"show_libraries":false,"token":"secret","custom":{"address":"private"}}`))
	scanWrite(t, cfg, "sodium-options.json", []byte(`{"quality":{"enable_vignette":true},"performance":{"use_fog_occlusion":false,"use_entity_culling":"secret","server":"example"},"token":"secret"}`))
	scanWrite(t, cfg, "accounts.json", []byte(`{"token":"secret"}`))
	r, mods := lab.review()
	choices := r.Configs()
	if len(choices) != 2 || choices[0].JSON != `{"show_libraries":false}` || choices[1].JSON != `{"performance":{"use_fog_occlusion":false},"quality":{"enable_vignette":true}}` {
		t.Fatal(choices)
	}
	ids := []string{mods["AANobbMI.jar"].ID}
	plain, _, err := r.Select(ids)
	if err != nil || plain.Manifest != encode(plain.entries) {
		t.Fatal("legacy format changed", err)
	}
	for _, bad := range [][]string{{"modmenu.json", "modmenu.json"}, {"accounts.json"}, {"../modmenu.json"}, {""}} {
		if _, _, err := r.SelectWithConfigs(ids, bad); err == nil {
			t.Fatal("selected", bad)
		}
	}
	if _, _, err := r.SelectWithConfigs(nil, []string{"sodium-options.json"}); err == nil {
		t.Fatal("config without selected mod")
	}
	settingsOnly, selected, err := r.SelectWithConfigs(nil, []string{"modmenu.json"})
	if err != nil || selected != nil || !selected.Current() {
		t.Fatal("settings without extra mods", err)
	}
	if resumed, e := RestoreProfile(t.Context(), lab.profile, "1.21.1", "0.16.14", settingsOnly.Manifest, nil); e != nil || !resumed.Current() {
		t.Fatal("could not resume settings without extra mods", e)
	}
	p, stamp, err := r.SelectWithConfigs(ids, []string{"sodium-options.json", "modmenu.json"})
	if err != nil || !stamp.Current() || !slices.Equal(choices, ManifestConfigs(p.Manifest)) {
		t.Fatal("selection", err)
	}
	if ManualDownloads(p.Manifest) || p.Manifest != plain.Manifest+".c1.010000200100" {
		t.Fatal("unexpected wire representation", p.Manifest)
	}
	digest := func(m string) string {
		d, e := Digest("1.21.1", "0.16.14", m)
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	review := func(m, d string) bool {
		info, e := Review(t.Context(), &http.Client{Transport: lab.fake}, "1.21.1", "0.16.14", m, d)
		if e != nil {
			return false
		}
		z, e := zip.NewReader(bytes.NewReader(info.Data), int64(len(info.Data)))
		if e != nil {
			t.Fatal(e)
		}
		for _, c := range choices {
			f, e := z.Open("client-overrides/config/" + c.File)
			if e != nil {
				t.Fatal(e)
			}
			b, e := io.ReadAll(f)
			f.Close()
			if e != nil || string(b) != c.JSON {
				t.Fatal(string(b), e)
			}
		}
		return true
	}
	if !review(p.Manifest, digest(p.Manifest)) || review(p.Manifest, digest(plain.Manifest)) {
		t.Fatal("digest binding")
	}
	_, _, manual := manualPack(t)
	_, manualRecords, _ := strings.Cut(manual.Manifest, ".")
	combined := plain.Manifest + "." + manualRecords + strings.TrimPrefix(p.Manifest, plain.Manifest)
	got, er := Review(t.Context(), &http.Client{Transport: lab.fake}, "1.21.1", "0.16.14", combined, digest(combined))
	if er != nil || len(got.Manual) != 1 || !ManualDownloads(combined) || !slices.Equal(ManifestConfigs(combined), choices) {
		t.Fatal("lost manual files or settings", er)
	}
	restored, err := RestoreManual("1.21.1", "fabric", "0.16.14", combined)
	if err != nil || len(restored) != 1 || restored[0].Page != got.Manual[0].Page || restored[0].Entry.Path != got.Manual[0].Entry.Path {
		t.Fatal("lost manual host summary", err)
	}
	onlyCore, _, err := r.Select(nil)
	if err != nil {
		t.Fatal(err)
	}
	wrong := onlyCore.Manifest + strings.TrimPrefix(p.Manifest, plain.Manifest)
	if review(wrong, digest(wrong)) {
		t.Fatal("guest accepted switches without matching project")
	}
	for _, bad := range []string{"", "000000000000", "012", "00112200112x", "000000000001.c1.000000000001"} {
		if _, e := Digest("1.21.1", "0.16.14", plain.Manifest+configPrefix+bad); e == nil {
			t.Fatal("accepted suffix", bad)
		}
	}
	scanWrite(t, cfg, "modmenu.json", []byte(`{"show_libraries":true}`))
	if !stamp.Current() || !slices.Equal(ManifestConfigs(p.Manifest), choices) || !review(p.Manifest, digest(p.Manifest)) {
		t.Fatal("editing settings changed an existing invitation")
	}
	if _, _, e := r.SelectWithConfigs(ids, []string{"modmenu.json"}); e == nil {
		t.Fatal("stale projection")
	}
	if resumed, e := RestoreProfile(t.Context(), lab.profile, "1.21.1", "0.16.14", p.Manifest, stamp.Added()); e != nil || !resumed.Current() {
		t.Fatal("settings edit revoked restored invitation", e)
	}
}

func TestConfigExcludesLinkedAndOversizeFiles(t *testing.T) {
	lab := newProfileLab(t)
	lab.add("mOgUt4GM", "required", lab.server, lab.profile)
	dir := filepath.Join(filepath.Dir(lab.profile), "config")
	path := filepath.Join(dir, "modmenu.json")
	for _, value := range []string{`{"compact_list":true}` + strings.Repeat(" ", 64<<10), `{"compact_list":false`, `{"compact_list":"private"}`} {
		scanWrite(t, dir, "modmenu.json", []byte(value))
		r, _ := lab.review()
		if len(r.Configs()) != 0 {
			t.Fatal("unsafe setting offered")
		}
	}
	scanWrite(t, dir, "modmenu.json", []byte(`{"compact_list":true}`))
	if err := os.Link(path, filepath.Join(dir, "secret.json")); err != nil {
		t.Skip(err)
	}
	if c := readClientConfig(lab.profile, 0); c.File != "" {
		t.Fatal("hardlink offered")
	}
}
