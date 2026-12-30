package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func leftoverGame() prismGame {
	return prismGame{label: "“Tekkit 2” (javaw.exe, PID 42)", pid: 42, age: time.Hour, hidden: true,
		profile: "Tekkit 2", program: "javaw.exe", client: true, created: 1000, writes: 7, counted: true}
}

// leftoverFixture replaces the process scan and Task Manager. It returns the
// games the next scan finds and how often Task Manager was opened.
func leftoverFixture(t *testing.T) (prismFixture, *[]prismGame, *int) {
	t.Helper()
	f := newPrismFixture(t)
	games, opened := []prismGame{leftoverGame()}, 0
	scan, settle, manager := prismGameScan, prismSettle, prismTaskManager
	prismGameScan = func(string) ([]prismGame, bool, bool) { return append([]prismGame(nil), games...), false, true }
	prismSettle = 0
	prismTaskManager = func(*app) error { opened++; return nil }
	t.Cleanup(func() { prismGameScan, prismSettle, prismTaskManager = scan, settle, manager })
	return f, &games, &opened
}

func findLeftover(t *testing.T, f prismFixture) map[string]any {
	t.Helper()
	result, err := f.run(t, "leftovers", prismRequest{})
	if err != nil {
		t.Fatal(err)
	}
	rows := result["games"].([]any)
	if len(rows) != 1 {
		t.Fatal(result)
	}
	return rows[0].(map[string]any)
}

func TestPrismLeftoverRecovery(t *testing.T) {
	f, _, opened := leftoverFixture(t)
	row := findLeftover(t, f)
	id, _ := row["id"].(string)
	if id == "" || row["profile"] != "Tekkit 2" || row["pid"] != float64(42) || row["program"] != "javaw.exe" {
		t.Fatal(row)
	}
	if _, err := f.run(t, "leftover", prismRequest{Check: id}); err == nil || *opened != 0 {
		t.Fatal("opened without confirmation", err)
	}
	result, err := f.run(t, "leftover", prismRequest{Check: id, Confirm: true})
	if err != nil || *opened != 1 {
		t.Fatal(result, err, *opened)
	}
	if message := result["message"].(string); !strings.Contains(message, "javaw.exe with PID 42") || !strings.Contains(message, "every other Java process alone") {
		t.Fatal(message)
	}
	for _, id := range []string{id, "", "unknown"} {
		if _, err := f.run(t, "leftover", prismRequest{Check: id, Confirm: true}); err == nil || *opened != 1 {
			t.Fatalf("accepted check %q: %v", id, err)
		}
	}
}

func TestPrismLeftoverBlocked(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*prismGame)
		want   string
	}{
		"visible":          {func(g *prismGame) { g.shown, g.hidden = true, false }, "open window"},
		"starting":         {func(g *prismGame) { g.age, g.hidden = prismStartup-time.Second, false }, "still be starting"},
		"unknown age":      {func(g *prismGame) { g.age, g.hidden = 0, false }, "still be starting"},
		"no window list":   {func(g *prismGame) { g.hidden = false }, "check for open windows"},
		"unknown profile":  {func(g *prismGame) { g.profile = "" }, "one Prism profile"},
		"server or script": {func(g *prismGame) { g.client = false }, "one Prism profile"},
		"no write count":   {func(g *prismGame) { g.counted = false }, "still saving"},
	} {
		t.Run(name, func(t *testing.T) {
			f, games, opened := leftoverFixture(t)
			id := findLeftover(t, f)["id"].(string)
			test.change(&(*games)[0])
			// Refused after confirmation, and never offered by a new check.
			if _, err := f.run(t, "leftover", prismRequest{Check: id, Confirm: true}); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Error(err)
			}
			row := findLeftover(t, f)
			if reason, _ := row["blocked"].(string); row["id"] != nil || !strings.Contains(reason, test.want) {
				t.Error(row)
			}
			if *opened != 0 {
				t.Error("opened Task Manager")
			}
		})
	}
}

func TestPrismLeftoverChanged(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*prismGame)
		want   string
	}{
		"reused PID":    {func(g *prismGame) { g.created++ }, "different game"},
		"other profile": {func(g *prismGame) { g.profile = "Friends" }, "different game"},
		"other program": {func(g *prismGame) { g.program = "java.exe" }, "different game"},
		"writing":       {func(g *prismGame) { g.writes++ }, "still writing"},
	} {
		t.Run(name, func(t *testing.T) {
			f, games, opened := leftoverFixture(t)
			id := findLeftover(t, f)["id"].(string)
			test.change(&(*games)[0])
			if _, err := f.run(t, "leftover", prismRequest{Check: id, Confirm: true}); err == nil || !strings.Contains(err.Error(), test.want) || *opened != 0 {
				t.Error(err, *opened)
			}
		})
	}

	f, games, opened := leftoverFixture(t)
	// A game that writes between the two readings isn't offered.
	prismGameScan = func(string) ([]prismGame, bool, bool) {
		(*games)[0].writes++
		return append([]prismGame(nil), *games...), false, true
	}
	if row := findLeftover(t, f); row["id"] != nil || row["blocked"] != errPrismWriting.Error() {
		t.Error(row)
	}
	prismGameScan = func(string) ([]prismGame, bool, bool) { return append([]prismGame(nil), *games...), false, true }

	id := findLeftover(t, f)["id"].(string)
	prismMu.Lock()
	_, err := f.run(t, "leftover", prismRequest{Check: id, Confirm: true})
	prismMu.Unlock()
	if err == nil || *opened != 0 {
		t.Error("opened during a Prism change", err)
	}

	id = findLeftover(t, f)["id"].(string)
	prismLeftovers.Lock()
	row := prismLeftovers.rows[id]
	row.expires = time.Now().Add(-time.Second)
	prismLeftovers.rows[id] = row
	prismLeftovers.Unlock()
	if _, err := f.run(t, "leftover", prismRequest{Check: id, Confirm: true}); err == nil || *opened != 0 {
		t.Error("used an expired check", err)
	}

	id = findLeftover(t, f)["id"].(string)
	*games = nil
	result, err := f.run(t, "leftover", prismRequest{Check: id, Confirm: true})
	if err != nil || *opened != 0 || !strings.Contains(result["message"].(string), "already closed") {
		t.Error(result, err)
	}
	// An incomplete scan must not claim that the game closed.
	prismGameScan = func(string) ([]prismGame, bool, bool) { return nil, false, false }
	if _, err := f.run(t, "leftovers", prismRequest{}); !errors.Is(err, errPrismUnchecked) {
		t.Error(err)
	}
}

func TestPrismActivity(t *testing.T) {
	pid := uint32(os.Getpid())
	created, before, ok := prismActivity(pid)
	if !ok || created <= 0 || time.Unix(0, created).After(time.Now()) {
		t.Fatal(created, before, ok)
	}
	putPrism(t, t.TempDir()+`\save`, []byte("world"))
	again, after, ok := prismActivity(pid)
	if !ok || again != created || after <= before {
		t.Fatal("missed a write", again, before, after, ok)
	}
}

func TestPrismRecoveryPanel(t *testing.T) {
	tools, panel := strings.Index(extras, "function initPrismTools()"), strings.Index(extras, "initPrismTools = (init")
	if tools < 0 || panel < tools {
		t.Fatal("the recovery panel is not added to the Prism tools")
	}
	for _, want := range []string{`ask("leftovers")`, `ask("leftover", {Check:game.id, Confirm:true})`, `ask("endleftover", {Check:game.id, Confirm:true})`, "confirm("} {
		if !strings.Contains(prismRecoveryJS, want) {
			t.Error("missing", want)
		}
	}
}

func TestPrismLeftoverCommand(t *testing.T) {
	const dir = "C:/Me/PrismLauncher/instances"
	const path = "\"-Djava.library.path=" + dir + "/Tekkit 2/natives\""
	const class = "org.prismlauncher.EntryPoint"
	const valid = "javaw.exe -Xmx4G " + path + " -cp NewLaunch.jar " + class
	accept := func(command string) bool { return prismClientCommand(command, dir, "Tekkit 2", "javaw.exe") }
	if !accept(valid) {
		t.Fatal("missed the quoted natives path")
	}
	for _, bad := range []string{
		strings.Replace(valid, class, class+"Test", 1),
		strings.Replace(valid, "javaw.exe", "minecraft.exe", 1),
		strings.Replace(valid, "-cp", "-jar", 1),
		strings.Replace(valid, "-cp", "other.Main -cp", 1),
		strings.Replace(valid, path, path+" "+path, 1),
		strings.Replace(valid, "/natives", "/minecraft", 1),
		strings.Replace(valid, "Tekkit 2", "Other", 1),
		strings.Replace(valid, dir, "C:/Other", 1),
		valid + " nogui",
	} {
		if accept(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestPrismLeftoverNeedsTwoHiddenScans(t *testing.T) {
	f, _, _ := leftoverFixture(t)
	first := true
	prismGameScan = func(string) ([]prismGame, bool, bool) {
		game := leftoverGame()
		if first {
			game.shown, game.hidden, first = true, false, false
		}
		return []prismGame{game}, false, true
	}
	if row := findLeftover(t, f); row["id"] != nil {
		t.Fatal("offered to end a game that just disappeared", row)
	}
}

// These are test binaries in a temporary folder. Never scan a player's games.
// The lock-only TestMain fixture stays alive until we close the input pipe.
func TestPrismLeftoverEndOnlyConfirmedChild(t *testing.T) {
	if prismVisibleWindows() == nil {
		t.Skip("requires a Windows desktop")
	}
	f := newPrismFixture(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	java := filepath.Join(t.TempDir(), "javaw.exe")
	if err := os.WriteFile(java, raw, 0700); err != nil {
		t.Fatal(err)
	}
	start := func(profile string) *exec.Cmd {
		t.Helper()
		cmd := exec.Command(java, "-Djava.library.path="+filepath.Join(f.root, profile, "natives"), "-cp", "NewLaunch.jar", "org.prismlauncher.EntryPoint")
		cmd.Env = append(os.Environ(), "GH_PAL_FIXTURE=lock-only")
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			input.Close()
			if cmd.ProcessState == nil {
				if err := cmd.Wait(); err != nil {
					t.Error("unexpected exit", profile, err)
				}
			}
		})
		return cmd
	}
	target, other := start("Tekkit 2"), start("Friends")
	scan, startup, settle, confirm := prismGameScan, prismStartup, prismSettle, prismConfirmEnd
	t.Cleanup(func() { prismGameScan, prismStartup, prismSettle, prismConfirmEnd = scan, startup, settle, confirm })
	prismStartup, prismSettle = 0, 100*time.Millisecond
	prismGameScan = func(dir string) ([]prismGame, bool, bool) {
		return scanPrismGames(dir, uint32(os.Getpid()))
	}
	check := func() string {
		t.Helper()
		result, err := f.run(t, "leftovers", prismRequest{})
		if err != nil {
			t.Fatal(err)
		}
		rows := result["games"].([]any)
		if len(rows) != 2 {
			t.Fatal("expected two test clients", result)
		}
		for _, raw := range rows {
			row := raw.(map[string]any)
			if row["pid"] == float64(target.Process.Pid) {
				if id, ok := row["id"].(string); ok {
					return id
				}
			}
		}
		t.Fatal("missing test client", result)
		return ""
	}
	approved, prompts := false, 0
	prismConfirmEnd = func(_ *app, g prismGame) bool {
		prompts++
		if g.pid != uint32(target.Process.Pid) || g.profile != "Tekkit 2" {
			t.Fatal("wrong process", g)
		}
		return approved
	}
	q := prismRequest{Check: check()}
	if _, err := f.run(t, "endleftover", q); err == nil || prompts != 0 {
		t.Fatal("missing confirmation", err)
	}
	q.Confirm = true
	if _, err := f.run(t, "endleftover", q); err != nil || prompts != 1 {
		t.Fatal("cancel failed", err)
	}
	approved = true
	if _, err := f.run(t, "endleftover", q); err == nil || prompts != 1 {
		t.Fatal("replayed a cancelled check", err)
	}
	q.Check = check()
	if _, err := f.run(t, "endleftover", q); err != nil || prompts != 2 {
		t.Fatal("could not close the selected test client", err)
	}
	if err := target.Wait(); err == nil || target.ProcessState.ExitCode() != 1 {
		t.Fatal("wrong target exit", err)
	}
	games, _, _ := prismGameScan(f.root)
	if len(games) != 1 || games[0].pid != uint32(other.Process.Pid) {
		t.Fatal("the other client should still be running", games)
	}
}
