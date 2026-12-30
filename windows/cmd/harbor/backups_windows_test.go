package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gameharbor/windows/internal/minecraft"
)

type backupsFixture struct {
	*app
	t            *testing.T
	local, drive string
}

func newBackupsFixture(t *testing.T) backupsFixture {
	t.Helper()
	f := backupsFixture{&app{home: t.TempDir(), host: minecraft.New()}, t, t.TempDir(), t.TempDir()}
	stopBackups()
	backupWork.backupJob = backupJob{ID: backupWork.ID}
	oldLocal, oldDrives := localData, listDrives
	localData = func() (string, error) { return f.local, nil }
	listDrives = func(string) []drive { return []drive{{ID: "X:", Label: "Spare (X:)", Free: 1 << 40, root: f.drive}} }
	t.Cleanup(func() {
		stopBackups()
		localData, listDrives = oldLocal, oldDrives
	})
	return f
}

func (f backupsFixture) write(parts ...string) {
	f.t.Helper()
	path := filepath.Join(parts[:len(parts)-1]...)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(parts[len(parts)-1]), 0600); err != nil {
		f.t.Fatal(err)
	}
}

func (f backupsFixture) worlds(game string) []savedWorld {
	f.t.Helper()
	worlds, err := f.savedWorlds(game)
	if err != nil {
		f.t.Fatal(game, err)
	}
	return worlds
}

func (f backupsFixture) worldNamed(game, name string) savedWorld {
	f.t.Helper()
	for _, w := range f.worlds(game) {
		if w.Name == name {
			return w
		}
	}
	f.t.Fatal("no world named ", name)
	return savedWorld{}
}

func (f backupsFixture) call(op string, q backupsRequest) error {
	f.t.Helper()
	raw, _ := json.Marshal(q)
	if _, err := f.backups(op, string(raw)); err != nil {
		return err
	}
	for range 400 {
		if job := currentJob(); !job.Busy {
			if job.Error != "" {
				return fmt.Errorf("%s", job.Error)
			}
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("job did not finish")
	return nil
}

func (f backupsFixture) palworld() HostRoom {
	f.t.Helper()
	room := HostRoom{ID: strings.Repeat("a", 32), Name: "Pals", Admin: strings.Repeat("b", 28), Game: Palworld, Network: "lan", Preset: "standard",
		Settings: map[string]float64{"players": 8, "xp": 1, "resources": 1, "capture": 1}}
	if !room.Valid() {
		f.t.Fatal("fixture room")
	}
	if err := writeValheim(filepath.Join(f.home, "dedicated-palworld.json"), []HostRoom{room}); err != nil {
		f.t.Fatal(err)
	}
	return room
}

func (f backupsFixture) snapshot(room HostRoom, text string) string {
	f.t.Helper()
	_, next, err := roomSnapshot(f.local, room)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(next, "SaveGames", "0", "WORLD", "Level.sav", text)
	f.write(next, "Config", "WindowsServer", "PalWorldSettings.ini", `AdminPassword="`+room.Admin+`"`)
	return next
}

func TestBackupsRoundTripEveryGame(t *testing.T) {
	f := newBackupsFixture(t)
	w, err := minecraft.Create(f.home, "Blocks", minecraft.Vanilla("26.3"))
	if err != nil {
		t.Fatal(err)
	}
	f.write(f.home, "world-"+w.ID, "world", "level.dat", "blocks")
	f.write(f.home, "world-"+w.ID, "world", "region", "r.0.0.mca", "region")
	w.Players = []string{"PrivatePlayer"}
	if _, err = minecraft.BackupWorld(f.home, w); err != nil {
		t.Fatal(err)
	}
	room := f.palworld()
	f.snapshot(room, "pals")
	vh := valheimProfile{ID: strings.Repeat("c", 24), Name: "Vikings", Network: "lan"}
	dir := filepath.Join(f.home, "Valheim", vh.ID)
	f.write(dir, "worlds_local", "Harbor.db", "vikings")
	f.write(dir, "worlds_local", "Harbor.fwl", "meta")
	if err = writeValheim(filepath.Join(dir, "profile.json"), vh); err != nil {
		t.Fatal(err)
	}
	if err = valheimAutoBackup(f.home, dir, vh.ID, "auto"); err != nil {
		t.Fatal(err)
	}
	tp := terrariaProfile{ID: strings.Repeat("d", 32), Name: "Diggers", Size: 1, Players: 4}
	dir = filepath.Join(f.home, "Terraria", tp.ID)
	f.write(dir, "harbor.wld", "diggers")
	if err = writeValheim(filepath.Join(dir, "profile.json"), tp); err != nil {
		t.Fatal(err)
	}
	if err = backupTerraWorld(dir, "auto"); err != nil {
		t.Fatal(err)
	}
	openSession(dir)
	for game, want := range map[string]string{"minecraft": "blocks", "palworld": "pals", "valheim": "vikings", "terraria": "diggers"} {
		worlds := f.worlds(game)
		if len(worlds) != 1 || len(worlds[0].Copies) != 1 || worlds[0].LastGood == 0 || worlds[0].Copies[0].Bytes == 0 {
			t.Fatal(game, worlds)
		}
		if crashed := worlds[0].Status == "crashed"; crashed != (game == "terraria") {
			t.Fatal(game, "status", worlds[0].Status)
		}
		q := backupsRequest{Game: game, World: worlds[0].ID, Copy: worlds[0].Copies[0].ID, Drive: "X:"}
		if err = f.call("export", q); err != nil {
			t.Fatal(game, "export", err)
		}
		q.Name = "Restored here"
		if err = f.call("restore", q); err != nil {
			t.Fatal(game, "restore", err)
		}
		saved, _ := filepath.Glob(filepath.Join(f.drive, driveFolder, game+" *"))
		if len(saved) != 1 {
			t.Fatal(game, saved)
		}
		record, err := os.ReadFile(filepath.Join(saved[0], driveRecord))
		filepath.WalkDir(saved[0], func(path string, d os.DirEntry, err error) error {
			if raw, _ := os.ReadFile(path); strings.Contains(string(raw), room.Admin) {
				t.Error("password on the drive", path)
			}
			return nil
		})
		if err != nil || strings.Contains(string(record), room.Admin) || strings.Contains(string(record), "PrivatePlayer") {
			t.Fatal("private details on the drive", game, err)
		}
		q = backupsRequest{Drive: "X:", Folder: filepath.Base(saved[0]), Name: "From the drive"}
		if err = f.call("import", q); err != nil {
			t.Fatal(game, "import", err)
		}
		if n := len(f.worlds(game)); n != 3 {
			t.Fatal(game, "worlds after both restores", n)
		}
		found := 0
		for _, root := range []string{f.home, f.local} {
			filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					if raw, _ := os.ReadFile(path); string(raw) == want {
						found++
					}
				}
				if err == nil && d.IsDir() && strings.HasPrefix(d.Name(), ".import-") {
					t.Error("left", path)
				}
				return nil
			})
		}
		if game != "palworld" && found != 4 || game == "palworld" && found != 3 {
			t.Fatal(game, "copies of the save", found)
		}
		// One changed byte must stop the copy from being used.
		filepath.WalkDir(filepath.Join(saved[0], "data"), func(path string, d os.DirEntry, err error) error {
			if raw, _ := os.ReadFile(path); string(raw) == want {
				os.WriteFile(path, []byte(strings.ToUpper(want)), 0600)
			}
			return nil
		})
		q.Name = "Damaged"
		if err = f.call("import", q); err == nil || !strings.Contains(err.Error(), "damaged") {
			t.Fatal(game, "used a damaged copy", err)
		}
		if n := len(f.worlds(game)); n != 3 {
			t.Fatal(game, "a damaged copy made a world", n)
		}
	}
	ini := "PublicName=Mine\r\nPassword=hidden\r\nRCONPassword=hidden\nDiscordToken=hidden\nResetID=5\n"
	if got := string(secretSetting.ReplaceAll([]byte(ini), []byte("$1"))); strings.Contains(got, "hidden") || !strings.Contains(got, "PublicName=Mine\r\nPassword=\r\n") || !strings.Contains(got, "ResetID=5") {
		t.Fatalf("%q", got)
	}
	if private("zomboid", `Server\harbor.ini`) != cleanSettings || private("zomboid", `Logs\chat.txt`) != leaveOut || private("zomboid", `db\harbor.db`) != 0 || private("minecraft", `config\x`) != 0 {
		t.Fatal("private files")
	}
	if partial, _ := filepath.Glob(filepath.Join(f.drive, driveFolder, ".partial-*")); len(partial) != 0 {
		t.Fatal(partial)
	}
	for _, folder := range []string{"..", `..\..`, "", `a\b`, "C:"} {
		if _, err = f.backups("import", trialText(t, backupsRequest{Drive: "X:", Folder: folder, Name: "Bad"})); err == nil {
			t.Fatal("opened", folder)
		}
	}
	// A link that leads out of the copy. Junctions need no special rights on Windows.
	outside := filepath.Join(t.TempDir(), "outside")
	f.write(outside, "level.dat", "x")
	linked := filepath.Join(f.drive, driveFolder, "linked")
	f.write(linked, driveRecord, `{"Format":1,"App":"windows","Game":"minecraft","World":"Bad","Profile":{},"Files":{"dir/level.dat":{"Size":1,"Hash":"2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881"}}}`)
	f.write(linked, "data", "keep", "x")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(linked, "data", "dir"), outside).CombinedOutput(); err != nil {
		t.Log("no junctions here", string(out))
	} else if err = f.call("import", backupsRequest{Drive: "X:", Folder: "linked", Name: "Bad"}); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatal("followed a junction", err)
	}
	// A drive with a path that climbs out of the world folder.
	bad := filepath.Join(f.drive, driveFolder, "bad")
	f.write(bad, driveRecord, `{"Format":1,"App":"windows","Game":"terraria","World":"Bad","Profile":{},"Files":{"../../out":{"Size":1,"Hash":"x"}}}`)
	f.write(bad, "data", "keep", "x")
	if err = f.call("import", backupsRequest{Drive: "X:", Folder: "bad", Name: "Bad"}); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Fatal(err)
	}
}

func TestCheckDriveCopy(t *testing.T) {
	f := newBackupsFixture(t)
	w, err := minecraft.Create(f.home, "Blocks", minecraft.Vanilla("26.3"))
	if err != nil {
		t.Fatal(err)
	}
	f.write(f.home, "world-"+w.ID, "world", "level.dat", "blocks")
	f.write(f.home, "world-"+w.ID, "world", "region", "r.0.0.mca", "region")
	if _, err = minecraft.BackupWorld(f.home, w); err != nil {
		t.Fatal(err)
	}
	parent, stale := filepath.Join(f.drive, driveFolder), time.Now().Add(-48*time.Hour)
	old := []string{filepath.Join(parent, ".partial-old"), filepath.Join(f.home, ".import-old"), filepath.Join(f.home, ".restore-old")}
	fresh := filepath.Join(parent, ".partial-new")
	f.write(fresh, "part", "x")
	for _, dir := range old {
		f.write(dir, "part", "x")
		if err = os.Chtimes(dir, stale, stale); err != nil {
			t.Fatal(err)
		}
	}
	world := f.worlds("minecraft")[0]
	q := backupsRequest{Game: "minecraft", World: world.ID, Copy: world.Copies[0].ID, Drive: "X:"}
	if err = f.call("export", q); err != nil {
		t.Fatal(err)
	}
	saved, _ := filepath.Glob(filepath.Join(parent, "minecraft *"))
	if len(saved) != 1 {
		t.Fatal(saved)
	}
	q = backupsRequest{Drive: "X:", Folder: filepath.Base(saved[0]), Name: "Bad"}
	if err = f.call("check", q); err != nil || !strings.Contains(currentJob().Message, "server settings can be read") || currentJob().Done != currentJob().Total {
		t.Fatal(currentJob(), err)
	}
	region, file := filepath.Join(saved[0], "data", "region", "r.0.0.mca"), filepath.Join(saved[0], driveRecord)
	good, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	change := func(edit func(*driveCopy)) func() {
		return func() {
			var record driveCopy
			if err := json.Unmarshal(good, &record); err != nil {
				t.Fatal(err)
			}
			edit(&record)
			f.write(file, trialText(t, record))
		}
	}
	for _, test := range []struct {
		name, want string
		spoil      func()
	}{
		{"missing", "damaged", func() { os.Remove(region) }},
		{"short", "damaged", func() { f.write(region, "reg") }},
		{"changed", "damaged", func() { f.write(region, "REGION") }},
		{"total", "damaged", change(func(r *driveCopy) { r.Bytes++ })},
		{"unlisted", "damaged", change(func(r *driveCopy) { r.Bytes -= r.Files["level.dat"].Size; delete(r.Files, "level.dat") })},
		{"settings", "settings", change(func(r *driveCopy) { r.Profile = json.RawMessage(`"x"`) })},
		{"version", "Minecraft version", change(func(r *driveCopy) { r.Profile = json.RawMessage(`{}`) })},
	} {
		test.spoil()
		for _, op := range []string{"check", "import"} {
			if err = f.call(op, q); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatal(test.name, op, err)
			}
		}
		f.write(region, "region")
		f.write(file, string(good))
	}
	badName := q
	badName.Name = "Bad&Name"
	if err = f.call("import", badName); err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatal("invalid title", err)
	}
	oldSpace := importSpace
	defer func() { importSpace = oldSpace }()
	importSpace = func(string) (int64, error) { return 64 << 20, nil }
	if err = f.call("import", q); err == nil || !strings.Contains(err.Error(), "free space") {
		t.Fatal("imported without space", err)
	}
	importSpace = oldSpace
	if n := len(f.worlds("minecraft")); n != 1 {
		t.Fatal("a refused copy made a world", n)
	}
	if err = f.call("check", q); err != nil {
		t.Fatal(err)
	}
	for _, dir := range old {
		if _, err = os.Lstat(filepath.Join(dir, "part")); err != nil {
			t.Fatal("removed an unrelated directory", dir, err)
		}
	}
	if _, err = os.Lstat(fresh); err != nil {
		t.Fatal("removed a recent copy", err)
	}
	f.write(file, "{")
	if n := driveCopies(f.home).(map[string]any)["unreadable"]; n != 1 {
		t.Fatal("unreadable copies", n)
	}
}

func trialText(t *testing.T, value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestDedicatedRetention(t *testing.T) {
	f := newBackupsFixture(t)
	room := f.palworld()
	dir := filepath.Join(f.local, "GameHarborWorlds", "palworld", room.ID)
	f.snapshot(room, "legacy")
	if err := startKeeping(dir); err != nil {
		t.Fatal(err)
	}
	f.snapshot(room, "pinned")
	manual, err := backupDedicated(f.home, f.local, room)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.call("pin", backupsRequest{Game: "palworld", World: room.ID, Copy: "Auto-00000002", Pinned: true}); err != nil {
		t.Fatal(err)
	}
	if keep := f.worlds("palworld")[0].Retention; keep == nil || *keep != 6 {
		t.Fatal("default retention")
	}
	for _, bad := range []backupsRequest{
		{Game: "palworld", World: room.ID, Retention: 1},
		{Game: "palworld", World: "..", Retention: 12},
		{Game: "valheim", World: room.ID, Retention: 12},
	} {
		if err := f.call("retention", bad); err == nil {
			t.Fatal("invalid limit or world", bad)
		}
	}
	set := func(n int) {
		t.Helper()
		if err := f.call("retention", backupsRequest{Game: "palworld", World: room.ID, Retention: n}); err != nil {
			t.Fatal(err)
		}
		if keep := f.worlds("palworld")[0].Retention; keep == nil || *keep != n {
			t.Fatal("retention not persisted", n)
		}
	}
	set(12)
	for i := range 13 {
		f.snapshot(room, fmt.Sprint(i))
		cleanSnapshots(dir)
	}
	count := func() int { return len(snapshotNumbers(filepath.Join(dir, "backups"))) }
	if count() != 14 {
		t.Fatal("expected 12 plus legacy and pinned", count())
	}
	f.write(dir, "retention.json", "broken")
	f.snapshot(room, "new")
	cleanSnapshots(dir)
	if count() != 15 {
		t.Fatal("unreadable limit should suspend cleanup")
	}
	set(6)
	if count() != 15 {
		t.Fatal("setting a limit must not clean up")
	}
	f.snapshot(room, "last")
	cleanSnapshots(dir)
	if got := snapshotNumbers(filepath.Join(dir, "backups")); fmt.Sprint(got) != "[1 2 12 13 14 15 16 17]" || !completeSave(manual, room.Game) {
		t.Fatal("expected legacy, pinned, last six and manual", got)
	}
}

func TestDedicatedCleanUp(t *testing.T) {
	f := newBackupsFixture(t)
	room := f.palworld()
	for i := range 9 { // Made by an older version, which never cleaned up.
		f.snapshot(room, fmt.Sprint("old ", i))
	}
	dir := filepath.Join(f.local, "GameHarborWorlds", "palworld", room.ID)
	next := func(i int) {
		if err := startKeeping(dir); err != nil {
			t.Fatal(err)
		}
		f.snapshot(room, fmt.Sprint("new ", i))
		cleanSnapshots(dir)
	}
	next(10)
	world := f.worlds("palworld")[0]
	if err := f.call("pin", backupsRequest{Game: "palworld", World: room.ID, Copy: world.Copies[0].ID, Pinned: true}); err != nil {
		t.Fatal(err)
	}
	for i := 11; i <= 20; i++ {
		next(i)
	}
	numbers := snapshotNumbers(filepath.Join(dir, "backups"))
	want := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 15, 16, 17, 18, 19, 20}
	if fmt.Sprint(numbers) != fmt.Sprint(want) {
		t.Fatal(numbers)
	}
	prior, _, err := roomSnapshot(f.local, room)
	if err != nil || filepath.Base(prior) != "00000020" {
		t.Fatal("clean-up must not stop the world from resuming", prior, err)
	}
	world = f.worlds("palworld")[0]
	fixed := 0
	for _, c := range world.Copies {
		if c.Fixed {
			fixed++
		}
		if c.Pinned != (c.ID == "Auto-00000010") {
			t.Fatal("pin", c)
		}
	}
	if fixed != 9 {
		t.Fatal("copies from before clean-up", fixed)
	}
	if err = f.call("pin", backupsRequest{Game: "palworld", World: room.ID, Copy: "Auto-00000010"}); err != nil {
		t.Fatal(err)
	}
	next(21)
	if directPath(filepath.Join(dir, "backups", "00000010")) {
		t.Fatal("an unpinned save returns to normal clean-up")
	}
}

func TestPinnedCopiesSurviveClean(t *testing.T) {
	f := newBackupsFixture(t)
	vh := valheimProfile{ID: strings.Repeat("c", 24), Name: "Vikings", Network: "lan"}
	vdir := filepath.Join(f.home, "Valheim", vh.ID)
	f.write(vdir, "worlds_local", "Harbor.fwl", "meta")
	tp := terrariaProfile{ID: strings.Repeat("d", 32), Name: "Diggers", Size: 1, Players: 4}
	tdir := filepath.Join(f.home, "Terraria", tp.ID)
	for path, value := range map[string]any{vdir: vh, tdir: tp} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeValheim(filepath.Join(path, "profile.json"), value); err != nil {
			t.Fatal(err)
		}
	}
	pinned := map[string]string{}
	for i := range 9 {
		f.write(vdir, "worlds_local", "Harbor.db", fmt.Sprint("v", i))
		f.write(tdir, "harbor.wld", fmt.Sprint("t", i))
		if err := valheimAutoBackup(f.home, vdir, vh.ID, "auto"); err != nil {
			t.Fatal(err)
		}
		if err := backupTerraWorld(tdir, "auto"); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			for _, game := range []string{"valheim", "terraria"} {
				w := f.worlds(game)[0]
				pinned[game] = w.Copies[0].ID
				if err := f.call("pin", backupsRequest{Game: game, World: w.ID, Copy: w.Copies[0].ID, Pinned: true}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for game, id := range pinned {
		w := f.worlds(game)[0]
		c, err := w.find(id)
		if err != nil || !c.Pinned || len(w.Copies) != 7 {
			t.Fatal(game, len(w.Copies), c, err)
		}
	}
}

func TestRetentionLink(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "retention.json")); err != nil {
		t.Skip(err)
	}
	if dedicatedRetention(dir) != 0 {
		t.Fatal("broken link must suspend rotation")
	}
}
