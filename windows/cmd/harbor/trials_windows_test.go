package main

import (
	"encoding/json"
	"gameharbor/windows/internal/minecraft"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func trialFixture(t *testing.T) (*app, minecraft.World, string) {
	t.Helper()
	home := t.TempDir()
	w, err := minecraft.Create(home, "Original", minecraft.Vanilla("26.3"))
	if err != nil {
		t.Fatal(err)
	}
	level := filepath.Join(home, "world-"+w.ID, "world", "level.dat")
	if err = os.MkdirAll(filepath.Dir(level), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(level, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	return &app{home: home, host: minecraft.New(), packs: minecraft.Presets()}, w, level
}

func trialPayload(t *testing.T, q trialRequest) string {
	t.Helper()
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	if raw, err := os.ReadFile(path); err != nil || string(raw) != want {
		t.Fatalf("%s: %q %v", path, raw, err)
	}
}

func TestBackupRestoresAsNewWorld(t *testing.T) {
	a, w, level := trialFixture(t)
	if _, err := minecraft.BackupWorld(a.home, w); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(level, []byte("after"), 0600); err != nil {
		t.Fatal(err)
	}
	backups, err := minecraft.Backups(a.home)
	if err != nil || len(backups) != 1 {
		t.Fatal(backups, err)
	}
	value, err := a.trials("restore", trialPayload(t, trialRequest{Backup: backups[0].ID, Name: "Restored"}))
	if err != nil {
		t.Fatal(err)
	}
	restored := value.(minecraft.World)
	if restored.ID == w.ID || restored.Name != "Restored" {
		t.Fatal(restored)
	}
	wantFile(t, level, "after")
	wantFile(t, filepath.Join(a.home, "world-"+restored.ID, "world", "level.dat"), "before")
	wantFile(t, filepath.Join(a.home, "backups", "backup-"+backups[0].ID, "world", "level.dat"), "before")
	if worlds, err := minecraft.Library(a.home); err != nil || len(worlds) != 2 {
		t.Fatal(worlds, err)
	}
	if _, err = a.trials("restore", trialPayload(t, trialRequest{Backup: "../" + w.ID, Name: "Bad"})); err == nil {
		t.Fatal("accepted an invalid backup ID")
	}
}

func TestCompareAndTrialCopy(t *testing.T) {
	a, w, level := trialFixture(t)
	fabric := minecraft.Presets()[1]
	value, err := a.trials("compare", trialPayload(t, trialRequest{World: w.ID, Pack: trialPackKey(fabric)}))
	if err != nil {
		t.Fatal(err)
	}
	if got := value.(modComparison); len(got.Added) != 2 || len(got.Removed) != 0 || !strings.HasPrefix(got.Added[0], "lithium") {
		t.Fatal(got)
	}
	trial, err := minecraft.CreateTrial(a.home, w, fabric)
	if err != nil {
		t.Fatal(err)
	}
	if trial.Options.Hours != 1 || trial.Pack.Loader != fabric.Loader || trial.Anyone {
		t.Fatal(trial)
	}
	copied := filepath.Join(minecraft.TrialRoot(a.home), "world-"+trial.ID, "world", "level.dat")
	if err = os.WriteFile(copied, []byte("trial"), 0600); err != nil {
		t.Fatal(err)
	}
	wantFile(t, level, "before")
	if worlds, err := minecraft.Library(a.home); err != nil || len(worlds) != 1 || worlds[0].Pack.Loader != "" {
		t.Fatal(worlds, err)
	}
	if trials, err := minecraft.Trials(a.home); err != nil || len(trials) != 1 || trials[0].Source != w.ID {
		t.Fatal(trials, err)
	}
	if _, err = minecraft.CreateTrial(a.home, w, minecraft.Vanilla(minecraft.Version)); err == nil {
		t.Fatal("accepted another Minecraft version")
	}
}

func TestBundledPackStaysWithItsWorld(t *testing.T) {
	f := newBackupsFixture(t)
	f.packs = minecraft.Catalog()
	packs := minecraft.TechnicServers()
	w, err := minecraft.Create(f.home, "Paired", packs[0])
	if err != nil {
		t.Fatal(err)
	}
	f.write(w.Directory(f.home), "world", "level.dat", "good")
	if _, err = f.trials("compare", trialPayload(t, trialRequest{World: w.ID, Pack: trialPackKey(packs[1])})); err == nil || !strings.Contains(err.Error(), "original pack") {
		t.Fatal("offered another pack for this world", err)
	}
	if _, err = f.trials("compare", trialPayload(t, trialRequest{World: w.ID, Pack: trialPackKey(packs[0])})); err != nil {
		t.Fatal(err)
	}
	if _, err = minecraft.BackupWorld(f.home, w); err != nil {
		t.Fatal(err)
	}
	saved := f.worldNamed("minecraft", "Paired")
	if saved.Instance != packs[0].Name || len(saved.Copies) != 1 {
		t.Fatal(saved)
	}
	if err = f.call("restore", backupsRequest{Game: "minecraft", World: w.ID, Copy: saved.Copies[0].ID, Name: "Earlier"}); err != nil {
		t.Fatal(err)
	}
	// This world never finished setup, so its copy has no pack settings.
	if text := currentJob().Message; !strings.Contains(text, packs[0].Name) || !strings.Contains(text, "default settings") {
		t.Fatal(text)
	}
	if note := packNote(minecraft.Backup{World: w, PackSettings: true}); !strings.Contains(note, "saved in this copy") {
		t.Fatal(note)
	}
	if restored := f.worldNamed("minecraft", "Earlier"); restored.ID == w.ID || restored.Instance != packs[0].Name {
		t.Fatal(restored)
	}
	wantFile(t, filepath.Join(w.Directory(f.home), "world", "level.dat"), "good")
}

func TestTrialRequiresConsentPlayersAndCopy(t *testing.T) {
	a, w, _ := trialFixture(t)
	for _, q := range []trialRequest{
		{World: w.ID, Players: "Alex"},
		{World: w.ID, Accepted: true},
	} {
		if _, err := a.trials("start", trialPayload(t, q)); err == nil {
			t.Fatal("started without consent or players")
		}
	}
	if trials, err := minecraft.Trials(a.home); err != nil || len(trials) != 0 {
		t.Fatal(trials, err)
	}
	w.Players = []string{"Alex"}
	if err := a.host.StartTrial(a.home, w, "", 25565); err == nil {
		t.Fatal("started a trial on the original world")
	}
	if _, err := a.trials("stop", ""); err == nil {
		t.Fatal("stopped without a trial")
	}
}
