package social

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCustomUpdateCarriesOnlyReviewedChoices(t *testing.T) {
	l := newUpdateLab(t)
	id, _ := l.install(t, guestScope, l.first)
	original := filepath.Join(l.instances, id)
	const memory = "OverrideMemory=true\nMinMemAlloc=512\nMaxMemAlloc=8192\n"
	cfg, err := os.ReadFile(filepath.Join(original, "instance.cfg"))
	if err != nil {
		t.Fatal(err)
	}
	compareWrite(t, filepath.Join(original, "instance.cfg"), append(cfg, []byte(memory+"PreLoadCommand=private\nJvmArgs=-Dsecret\n")...))
	game := filepath.Join(original, "minecraft")
	for path, data := range map[string]string{"resourcepacks/Colors.ZIP": "pack", "resourcepacks/Off.zip.disabled": "skip", "resourcepacks/.hidden.zip": "skip", "shaderpacks/Light.zip": "light", "shaderpacks/other.jar": "skip", "options.txt": "private", "config/secret.json": "secret"} {
		compareWrite(t, filepath.Join(game, path), []byte(data))
	}
	if err := os.Link(filepath.Join(game, "options.txt"), filepath.Join(game, "resourcepacks", "linked.zip")); err != nil {
		t.Fatal(err)
	}
	status := l.review(t, guestScope, l.second)
	if len(status.Updates) != 1 {
		t.Fatal(status.Updates)
	}
	x := status.Updates[0].Extras
	if x == nil || x.Memory == nil || x.Memory.Settings() != memory || x.Resources == nil || x.Resources.Count != 1 || x.Shaders == nil || x.Shaders.Count != 1 {
		t.Fatalf("%+v", x)
	}
	wire, _ := json.Marshal(status)
	if bytes.Contains(wire, []byte("secret")) || bytes.Contains(wire, []byte("Colors.ZIP")) || bytes.Contains(wire, []byte(original)) {
		t.Fatal("local details exposed")
	}
	if x, e := chooseExtras(status.Updates, nil); x != nil || e != nil {
		t.Fatal("enabled by default")
	}
	if _, e := chooseExtras(status.Updates, &UpdateSelection{Profile: "../other", Memory: true}); e == nil {
		t.Fatal("unlisted source")
	}
	selection := &UpdateSelection{Profile: id, Resources: true, Shaders: true, Memory: true}
	chosen, err := chooseExtras(status.Updates, selection)
	if err != nil {
		t.Fatal(err)
	}
	i := customGuestInvite()
	i.CustomDigest = l.second.Digest
	p := &localPack{invite: i, scope: guestScope, info: l.second, status: PackProgress{Custom: true}, carry: chosen}
	p.install(t.Context(), l.instances, l.home)
	if p.status.State != "ready" || p.status.Profile == id {
		t.Fatal(p.status)
	}
	copy := filepath.Join(l.instances, p.status.Profile)
	raw, err := os.ReadFile(filepath.Join(copy, "instance.cfg"))
	if err != nil || !strings.Contains(string(raw), memory) || strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "private") {
		t.Fatal(string(raw), err)
	}
	for path, expected := range map[string]string{"resourcepacks/Colors.ZIP": "pack", "shaderpacks/Light.zip": "light", "resourcepacks/linked.zip": "", "resourcepacks/Off.zip.disabled": "", "resourcepacks/.hidden.zip": "", "shaderpacks/other.jar": "", "options.txt": "", "config/secret.json": ""} {
		got, err := os.ReadFile(filepath.Join(copy, "minecraft", path))
		if string(got) != expected || (expected == "") != os.IsNotExist(err) {
			t.Fatal(path, string(got), err)
		}
	}
	if again, fetched := l.install(t, guestScope, l.second); again != p.status.Profile || fetched != 0 {
		t.Fatal("copied packs broke reuse")
	}
	if b, e := os.ReadFile(filepath.Join(original, "instance.cfg")); e != nil || !bytes.Contains(b, []byte("private")) {
		t.Fatal("original changed")
	}
}

func TestCustomUpdateStaleChoiceDiscardsStage(t *testing.T) {
	l := newUpdateLab(t)
	id, _ := l.install(t, guestScope, l.first)
	path := filepath.Join(l.instances, id, "minecraft", "shaderpacks", "Chosen.zip")
	compareWrite(t, path, []byte("one"))
	status := l.review(t, guestScope, l.second)
	if _, err := chooseExtras(status.Updates, &UpdateSelection{Profile: id, Resources: true}); err == nil {
		t.Fatal("unoffered group")
	}
	chosen, err := chooseExtras(status.Updates, &UpdateSelection{Profile: id, Shaders: true})
	if err != nil {
		t.Fatal(err)
	}
	compareWrite(t, path, []byte("two"))
	i := customGuestInvite()
	i.CustomDigest = l.second.Digest
	p := &localPack{invite: i, scope: guestScope, info: l.second, status: PackProgress{Custom: true}, carry: chosen}
	p.install(t.Context(), l.instances, l.home)
	if p.status.State != "failed" || p.status.Profile != "" || !strings.Contains(p.status.Note, "changed") {
		t.Fatal(p.status)
	}
	if files, e := os.ReadDir(l.instances); e != nil || len(files) != 1 || files[0].Name() != id {
		t.Fatal("stage left behind", files, e)
	}
}

func TestCustomUpdateMemoryValidation(t *testing.T) {
	d := t.TempDir()
	root, err := os.OpenRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	cfg := filepath.Join(d, "instance.cfg")
	const limits = "[General]\nOverrideMemory=true\nMinMemAlloc=512\nMaxMemAlloc=4096"
	for _, bad := range []string{
		limits + "\nMaxMemAlloc=2048", limits + "0", limits + " --unsafe",
		strings.Replace(limits, "512", "8192", 1), strings.Replace(limits, "true", "false", 1),
	} {
		compareWrite(t, cfg, []byte(bad))
		if profileMemory(root) != nil {
			t.Fatal("accepted", bad)
		}
	}
	compareWrite(t, cfg, []byte(limits))
	if profileMemory(root) == nil {
		t.Fatal("valid override not offered")
	}
	if err := os.Link(cfg, filepath.Join(d, "linked.cfg")); err != nil {
		t.Skip(err)
	}
	if profileMemory(root) != nil {
		t.Fatal("accepted linked settings")
	}
}
