package minecraft

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func packTestWrite(t *testing.T, dir, name, text string) {
	t.Helper()
	file := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func packTestRead(dir, name string) string {
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		return "missing"
	}
	return string(raw)
}

// A played world of a bundled pack, with settings that differ from the defaults.
func packTestWorld(t *testing.T, root string, r *technicRelease) (World, string) {
	t.Helper()
	w, err := Create(root, "Paired", r.pack())
	if err != nil {
		t.Fatal(err)
	}
	dir := w.directory(root)
	if err = r.install(t.Context(), dir, technicFixture(t, r.folders[0]+"/a.txt", "data")); err != nil {
		t.Fatal(err)
	}
	packTestWrite(t, dir, "world/level.dat", "good")
	packTestWrite(t, dir, "config/a.cfg", "edited")
	packTestWrite(t, dir, "mods/memory_repo/b.jar", "extracted")
	return w, dir
}

func TestBundledPackRollback(t *testing.T) {
	for i := range technicReleases {
		r := &technicReleases[i]
		t.Run(r.name, func(t *testing.T) {
			root := t.TempDir()
			w, dir := packTestWorld(t, root, r)
			b, err := BackupWorld(root, w)
			if err != nil || !b.PackSettings {
				t.Fatal(b, err)
			}
			// The session after the backup goes badly.
			packTestWrite(t, dir, "world/level.dat", "bad")
			packTestWrite(t, dir, "config/a.cfg", "bad")

			restored, err := RestoreBackup(root, b.ID, "Rolled back")
			if err != nil {
				t.Fatal(err)
			}
			if restored.ID == w.ID || restored.Anyone || restored.Pack.technic() != r {
				t.Fatal(restored)
			}
			target := restored.directory(root)
			// The next start adds the mods and keeps the restored settings.
			if err = r.install(t.Context(), target, technicFixture(t, r.folders[0]+"/a.txt", "data")); err != nil {
				t.Fatal(err)
			}
			for name, want := range map[string]string{
				"world/level.dat": "good", "config/a.cfg": "edited", "scripts/a.zs": "script", r.folders[0] + "/a.txt": "data",
				"mods/a.jar": "mod", "mods/notes.txt": "notes", "mods/memory_repo/b.jar": "missing",
			} {
				if got := packTestRead(target, name); got != want {
					t.Errorf("restored %s: %s", name, got)
				}
			}
			if packTestRead(dir, "world/level.dat") != "bad" || packTestRead(dir, "config/a.cfg") != "bad" {
				t.Error("restoring changed the original world")
			}
			_, saved, err := loadBackup(root, b.ID)
			if err != nil || packTestRead(saved, "world/level.dat") != "good" || packTestRead(saved, packFolder+"/config/a.cfg") != "edited" ||
				packTestRead(saved, packFolder+"/mods/a.jar") != "missing" {
				t.Error("wrong backup after restoring", err)
			}
		})
	}
}

func TestBundledPackBackupWithoutSettings(t *testing.T) {
	root := t.TempDir()
	r := &technicReleases[0]
	w, dir := packTestWorld(t, root, r)

	// A backup that lost its settings must not quietly fall back to the defaults.
	b, err := BackupWorld(root, w)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.RemoveAll(filepath.Join(backupRoot(root), "backup-"+b.ID, packFolder)); err != nil {
		t.Fatal(err)
	}
	if _, err = RestoreBackup(root, b.ID, "Damaged"); err == nil {
		t.Fatal("restored without the recorded settings")
	}
	if worlds, err := Library(root); err != nil || len(worlds) != 1 {
		t.Fatal("a failed restore left a world", worlds, err)
	}
	if left, _ := filepath.Glob(filepath.Join(root, ".restore-*")); len(left) != 0 {
		t.Fatal(left)
	}

	// Older backups and unfinished setups hold just the world. The pack's own
	// first setup then supplies the defaults.
	if err = os.Remove(filepath.Join(dir, technicMarker)); err != nil {
		t.Fatal(err)
	}
	if b, err = BackupWorld(root, w); err != nil || b.PackSettings {
		t.Fatal(b, err)
	}
	restored, err := RestoreBackup(root, b.ID, "World only")
	if err != nil {
		t.Fatal(err)
	}
	if target := restored.directory(root); packTestRead(target, technicMarker) != "missing" || packTestRead(target, "world/level.dat") != "good" {
		t.Fatal("wrong files in a restore without settings")
	}
}

func TestLinkedPackSettingsKeepWorldBackup(t *testing.T) {
	root := t.TempDir()
	w, dir := packTestWorld(t, root, &technicReleases[0])
	outside := t.TempDir()
	packTestWrite(t, outside, "secret.cfg", "outside")
	if err := os.RemoveAll(filepath.Join(dir, "config")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "config")); err != nil {
		t.Skip(err)
	}
	b, err := BackupWorld(root, w)
	if err != nil || b.PackSettings {
		t.Fatal(b, err)
	}
	saved := filepath.Join(backupRoot(root), "backup-"+b.ID)
	if packTestRead(saved, "world/level.dat") != "good" || packTestRead(saved, packFolder+"/config/secret.cfg") != "missing" {
		t.Fatal("followed a link out of the world folder")
	}
}

func TestBundledPackTrial(t *testing.T) {
	root := t.TempDir()
	w, dir := packTestWorld(t, root, &technicReleases[0])
	if _, err := CreateTrial(root, w, technicReleases[1].pack()); err == nil || !strings.Contains(err.Error(), technicReleases[0].name) {
		t.Fatal("tried another pack on this world", err)
	}
	if trials, err := Trials(root); err != nil || len(trials) != 0 {
		t.Fatal(trials, err)
	}
	trial, err := CreateTrial(root, w, w.Pack)
	if err != nil {
		t.Fatal(err)
	}
	copied := trial.directory(TrialRoot(root))
	if packTestRead(copied, "config/a.cfg") != "edited" || packTestRead(copied, technicMarker) == "missing" {
		t.Fatal("the trial does not use this world's pack settings")
	}
	packTestWrite(t, copied, "config/a.cfg", "trial")
	packTestWrite(t, copied, "world/level.dat", "trial")
	if packTestRead(dir, "config/a.cfg") != "edited" || packTestRead(dir, "world/level.dat") != "good" {
		t.Fatal("the trial changed the original world")
	}
}
