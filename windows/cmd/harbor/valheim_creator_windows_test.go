package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestValheimCreatorAndRestore(t *testing.T) {
	home := t.TempDir()
	req := valheimRequest{Profile: valheimProfile{Name: "Village", Network: "crossplay", ModPack: "builder", Preset: "hard", SaveInterval: 900, AutoBackups: 8}, Password: "secret432"}
	run := func(action string) (any, error) {
		blob, _ := json.Marshal(req)
		return handleValheim(home, action, string(blob))
	}
	saved, e := run("save")
	if e != nil {
		t.Fatal(e)
	}
	req.Profile = *saved.(*valheimProfile)
	if _, e = run("start"); e == nil || !strings.Contains(e.Error(), "Review") {
		t.Fatal("missing mod approval", e)
	}
	dir := filepath.Join(home, "Valheim", req.Profile.ID)
	args := strings.Join(valheimArgs(dir, req, 2458), " ")
	if !strings.Contains(args, "-preset hard -saveinterval 900 -backups 8") || !strings.Contains(args, "-crossplay") {
		t.Fatal("missing world options")
	}
	for _, file := range []string{"Harbor.db", "Harbor.fwl"} {
		if e = writeOptions(filepath.Join(dir, "worlds_local", file), "before"); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = run("backup"); e != nil {
		t.Fatal(e)
	}
	rows, e := run("backups")
	if e != nil || len(rows.([]string)) != 1 {
		t.Fatal(e, rows)
	}
	req.CopyName = "Backup"
	req.Backup = "../outside"
	if _, e = run("restore"); e == nil {
		t.Fatal("unsafe backup")
	}
	req.Backup = rows.([]string)[0]
	req.Profile.ModPack = ""
	if _, e = run("save"); e == nil {
		t.Fatal("modded world changed to vanilla")
	}
	if e = writeOptions(filepath.Join(dir, "worlds_local", "Harbor.db"), "after"); e != nil {
		t.Fatal(e)
	}
	copy, e := run("restore")
	if e != nil {
		t.Fatal(e)
	}
	p := copy.(*valheimProfile)
	if p.ID == req.Profile.ID || p.ModPack != "builder" || p.Preset != "hard" || p.Name != "Backup" {
		t.Fatal(p)
	}
	for id, want := range map[string]string{p.ID: "before", req.Profile.ID: "after"} {
		got, e := os.ReadFile(filepath.Join(home, "Valheim", id, "worlds_local", "Harbor.db"))
		if e != nil || string(got) != want {
			t.Fatal("backup replaced original", e)
		}
	}
	req.Profile.Preset = "-public"
	if _, e = run("save"); e == nil {
		t.Fatal("unknown preset")
	}
}

func TestValheimRotatingSaveSlots(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"_main.1.db2", "_main.1.fwl2", "_main.1.chunks", "_main.2.ok"} {
		if e := writeOptions(filepath.Join(root, "Harbor", name), "fixture"); e != nil {
			t.Fatal(e)
		}
	}
	if valheimWorldComplete(root) {
		t.Fatal("mixed incomplete slots")
	}
	if e := writeOptions(filepath.Join(root, "Harbor", "_main.1.ok"), "done"); e != nil {
		t.Fatal(e)
	}
	if !valheimWorldComplete(root) {
		t.Fatal("complete modern Valheim world missed")
	}
}

func TestValheimStaleEnginesNeedOwnershipAndLock(t *testing.T) {
	root, steam := t.TempDir(), t.TempDir()
	if e := os.WriteFile(filepath.Join(steam, "valheim_server.exe"), []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	stale, e := vhStageFiles(root, steam, nil)
	if e != nil {
		t.Fatal(e)
	}
	unowned := filepath.Join(root, ".valheim-run-999999999999")
	if e = os.Mkdir(unowned, 0700); e != nil {
		t.Fatal(e)
	}
	wrong, e := vhStageFiles(root, steam, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(wrong+".owner", []byte(strings.Repeat("X", 26)), 0600); e != nil {
		t.Fatal(e)
	}
	lock, e := valheimLock(root)
	if e != nil {
		t.Fatal(e)
	}
	defer lock.Close()
	if other, e := valheimLock(root); e == nil {
		other.Close()
		t.Fatal("duplicate lock")
	}
	vhCleanStages(root, nil)
	if !directPath(stale) {
		t.Fatal("cleanup without ownership lock")
	}
	locked, e := os.Open(filepath.Join(stale, "valheim_server.exe"))
	if e != nil {
		t.Fatal(e)
	}
	vhCleanStages(root, lock)
	locked.Close()
	if !regularFile(filepath.Join(stale, vhStageMarker)) || !regularFile(stale+".owner") {
		t.Fatal("lost markers while engine file locked")
	}
	vhCleanStages(root, lock)
	if _, e = os.Lstat(stale); !os.IsNotExist(e) {
		t.Fatal("stale stage retained", e)
	}
	if !directPath(unowned) || !directPath(wrong) {
		t.Fatal("unowned directory removed")
	}
}

func TestValheimModIsolation(t *testing.T) {
	steam, root := t.TempDir(), t.TempDir()
	if e := os.WriteFile(filepath.Join(steam, "valheim_server.exe"), []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := vhNeeded("bedtime", true); e == nil {
		t.Fatal("server only pack sent to client")
	}
	pins, e := vhNeeded("builder", true)
	if e != nil || slices.Contains(pins, vhBedtime) || !slices.Contains(pins, vhBoxes) {
		t.Fatal(pins, e)
	}
	if !strings.Contains(valheimGuestHint("builder"), vhBoxes.version) {
		t.Fatal("missing client requirement")
	}
	var raw bytes.Buffer
	z := zip.NewWriter(&raw)
	for _, name := range []string{"AzuAreaRepair.dll", "../outside.dll", "trick.bat"} {
		f, _ := z.Create(name)
		f.Write([]byte("data"))
	}
	z.Close()
	files := map[string][]byte{}
	if vhReadPackage(vhRepair, raw.Bytes(), files) == nil {
		t.Fatal("unchecked data")
	}
	test := vhRepair
	sum := sha256.Sum256(raw.Bytes())
	test.digest = hex.EncodeToString(sum[:])
	if e := vhReadPackage(test, raw.Bytes(), files); e != nil || len(files) != 1 {
		t.Fatal("unexpected files", e)
	}
	stage, e := vhStageFiles(root, steam, files)
	if e != nil {
		t.Fatal(e)
	}
	if !regularFile(filepath.Join(stage, "BepInEx/plugins/AzuAreaRepair.dll")) || regularFile(filepath.Join(steam, "BepInEx/plugins/AzuAreaRepair.dll")) {
		t.Fatal("isolation failure")
	}
	os.WriteFile(filepath.Join(steam, "winhttp.dll"), []byte("third party"), 0600)
	if _, e := vhStageFiles(root, steam, files); e == nil {
		t.Fatal("accepted modified engine")
	}
}

func TestValheimPinnedPayloads(t *testing.T) {
	if os.Getenv("HARBOR_CHECK_VALHEIM_DOWNLOADS") != "1" {
		t.Skip("opt-in package download test, no execution")
	}
	for _, player := range []bool{false, true} {
		files, e := vhDownload("builder", player)
		if e != nil {
			t.Fatal(e)
		}
		if (files["BepInEx/plugins/Bedtime/Bedtime.dll"] != nil) == player || files["winhttp.dll"] == nil || files["BepInEx/plugins/AzuCraftyBoxes.dll"] == nil {
			t.Fatal("incomplete or wrong package")
		}
	}
}
