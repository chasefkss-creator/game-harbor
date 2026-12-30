package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"golang.org/x/sys/windows"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"gameharbor/windows/internal/preflight"
)

func qaPasswordMatches(ini, want string) bool {
	if want == "" {
		return false
	}
	found := false
	for _, line := range strings.Split(ini, "\n") {
		key, value, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		if ok && strings.TrimSpace(key) == "Password" {
			if found || value != want {
				return false
			}
			found = true
		}
	}
	return found
}

func TestQAConfigPassword(t *testing.T) {
	for _, ini := range []string{"Password=fresh\nOther=1\n", "Other=1\r\nPassword=fresh\r\n"} {
		if !qaPasswordMatches(ini, "fresh") {
			t.Fatal("password missed")
		}
	}
	for _, ini := range []string{"RCONPassword=fresh\n", "Password=old\n", "Password=\n", "Password=fresh\nPassword=old\n"} {
		if qaPasswordMatches(ini, "fresh") {
			t.Fatal("accepted unprotected or conflicting configuration")
		}
	}
}

// Requires the installed Build 42 tool and room for two private engine
// copies. No Steam login, public discovery or real saved worlds. Local
// Workshop copies are loaded only with GH_ZOMBOID_LOCAL_MODS=1.
func TestZomboidIsolatedSmoke(t *testing.T) {
	if os.Getenv("GH_ZOMBOID_SMOKE") != "1" {
		t.Skip("opt-in real Zomboid server test")
	}
	installed := dedicatedInstall(Zomboid)
	if installed == "" {
		t.Fatal("Install the Build 42 server tool first")
	}
	local := t.TempDir()
	var secret [14]byte
	rand.Read(secret[:])
	room := HostRoom{ID: strings.Repeat("d", 32), Name: "Harbor isolated test", Password: "", Admin: hex.EncodeToString(secret[:]), Game: Zomboid, Network: "lan", Preset: "standard", port: 37621, Settings: map[string]float64{"players": 2, "xp": 1, "day": 1, "zombies": 0.65}}
	stages := []string{"save", "crash", "recover"}
	modded := os.Getenv("GH_ZOMBOID_LOCAL_MODS") == "1"
	if modded {
		stages = []string{"local-mods"}
		room.port = 37631
		room.Mods = []DedicatedMod{{Workshop: "3508537032", ID: "NeatUI_Framework"}, {Workshop: "3451167732", ID: "ModernStatus"}}
	}
	for _, stage := range stages {
		room.sessionPassword = rand.Text()[:16]
		for _, port := range []int{room.port, room.port + 1} {
			c, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
			if e != nil {
				t.Fatal("QA port busy", e)
			}
			c.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
		var cmd *exec.Cmd
		var ready, recovered bool
		t.Log("starting", stage)
		e := runServer(ctx, room, local, installed, func() {
			ready = true
			t.Log("ready", stage)
			if stage == "crash" {
				time.Sleep(4 * time.Second)
				if err := cmd.Process.Kill(); err != nil {
					t.Error(err)
					cancel()
				}
			} else {
				cancel()
			}
		}, func() { recovered = true }, func(c *exec.Cmd) {
			cmd = c
			c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_CONSOLE}
			for i, x := range c.Args {
				if x == "-Dzomboid.steam=1" {
					c.Args[i] = "-Dzomboid.steam=0"
				}
				if x == "-Xmx8g" {
					c.Args[i] = "-Xmx3g"
				}
			}
			c.Args = append([]string{c.Args[0], "-Duser.home=" + local, "-Djava.io.tmpdir=" + local}, c.Args[1:]...)
			c.Args = append(c.Args, "-nosteam", "-ip", "127.0.0.1")
			config := filepath.Join(dedicatedWorld(c.Dir, Zomboid), "Server", "harbor.ini")
			data, err := os.ReadFile(config)
			if err != nil {
				t.Fatal(err)
			}
			b := string(data)
			// The order of generated INI entries is unspecified, including the first key.
			if !qaPasswordMatches(b, room.sessionPassword) {
				t.Fatal("missing generated server password")
			}

			if modded {
				// Offline QA uses private copies in the cache, avoiding Steam
				// downloads, subscription changes or Workshop auto-updates.
				b = strings.Replace(b, "WorkshopItems=3508537032;3451167732", "WorkshopItems=", 1)
				root := filepath.Join(steamApps(), "workshop", "content", "108600")
				for i, folder := range []string{"NeatUI_Framework", "MS"} {
					from := filepath.Join(root, room.Mods[i].Workshop, "mods", folder)
					to := filepath.Join(dedicatedWorld(c.Dir, Zomboid), "mods", folder)
					if e := copyServerFiles(ctx, from, to, false); e != nil {
						t.Fatal(e)
					}
				}
			}
			if err = os.WriteFile(config, []byte(b), 0600); err != nil {
				t.Fatal(err)
			}
		}, signalServer)
		cancel()
		if !ready {
			t.Fatal("did not reach server readiness", stage, e)
		}
		prior, next, err := roomSnapshot(local, room)
		if err != nil || !completeSave(prior, Zomboid) {
			t.Fatal("missing prior save", err)
		}
		choices, err := recoveryChoices(room.Game, prior, next)
		if err != nil {
			t.Fatal(err)
		}
		if stage == "crash" {
			if e == nil || len(choices) != 2 || choices[0].ID == "" {
				t.Fatal("crash did not retain a recoverable copy", e)
			}
			room.recovery = choices[0].ID
		} else if e != nil || len(choices) != 0 || recovered != (stage == "recover") {
			t.Fatal("unclean stop or failed recovery", stage, e)
		}
		t.Log("completed", stage, filepath.Base(prior))
	}
}

// Runs the actual server under a test-owned directory. Never publish a
// community lobby, advertise an address, or load any third-party code.
func TestPalworldIsolatedSmoke(t *testing.T) {
	if os.Getenv("GH_PALWORLD_SMOKE") != "1" {
		t.Skip("opt-in local Palworld server test")
	}
	installed := dedicatedInstall(Palworld)
	if installed == "" {
		t.Fatal("Install the Steam PalServer tool first")
	}
	local := t.TempDir()
	for _, port := range []int{37641, 37642} {
		c, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
		if e != nil {
			t.Fatal("QA port busy", e)
		}
		c.Close()
	}
	var secret [14]byte
	rand.Read(secret[:])
	room := HostRoom{ID: strings.Repeat("e", 32), Name: "Local QA", Admin: hex.EncodeToString(secret[:]), Game: Palworld, Network: "lan", Preset: "standard", port: 37641, sessionPassword: rand.Text()[:16],
		Settings: map[string]float64{"players": 2, "xp": 1, "resources": 1, "capture": 1, "raids": 0, "spawn": 0.5, "daySpeed": 2}}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	// Match a GUI host with no console. The only attach target is the new
	// hidden console created for the test-owned server.
	windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole").Call()
	var ready bool
	t.Log("preparing private PalServer copy")
	err := runServer(ctx, room, local, installed, func() {
		ready = true
		t.Log("reached PalServer readiness; waiting for a new autosave")
		cancel()
	}, func() { t.Error("unexpected recovery") }, func(c *exec.Cmd) {
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_CONSOLE}
		c.Args = append(c.Args, "-MULTIHOME=127.0.0.1", "-NoSteam", "-NoEOS", "-unattended", "-NoCrashDialog", "-NoSplash", "-NoSound", "-NullRHI")
		c.Env = append(os.Environ(), "LOCALAPPDATA="+local, "APPDATA="+local, "USERPROFILE="+local, "TEMP="+local, "TMP="+local)
		config := filepath.Join(dedicatedWorld(c.Dir, Palworld), "Config/WindowsServer/PalWorldSettings.ini")
		raw, e := os.ReadFile(config)
		if e != nil {
			t.Fatal(e)
		}
		body := string(raw)
		if !strings.Contains(body, "ServerPassword=\""+room.sessionPassword+"\"") || !strings.Contains(body, "RCONEnabled=False") || !strings.Contains(body, "RESTAPIEnabled=False") {
			t.Fatal("cannot secure QA server")
		}
	}, signalServer)
	if err != nil || !ready {
		t.Fatal("private PalServer startup, save and stop", err)
	}
	prior, next, err := roomSnapshot(local, room)
	if err != nil || !completeSave(prior, Palworld) {
		t.Fatal("missing save", err)
	}
	pending, err := recoveryChoices(Palworld, prior, next)
	if err != nil || len(pending) != 0 {
		t.Fatal("unclean shutdown", err)
	}
	t.Log("verified saved world", filepath.Base(prior))
}

// The app's own Valheim worker, as a child of the test below.
func TestValheimWorkerChild(t *testing.T) {
	if os.Getenv("GH_VALHEIM_WORKER") != "1" {
		return
	}
	os.Args = []string{os.Args[0], "--valheim-worker"}
	valheimWorker()
}

// Runs the installed Valheim server on the home network with a private folder:
// start, stop, copy, bring the copy back, and start the restored world.
func TestValheimIsolatedSmoke(t *testing.T) {
	if os.Getenv("GH_VALHEIM_SMOKE") != "1" {
		t.Skip("opt-in real Valheim server test")
	}
	f := newBackupsFixture(t)
	t.Setenv("LOCALAPPDATA", f.home)
	f.home = filepath.Join(f.home, "Game Harbor Host")
	nets, err := preflight.Networks()
	if err != nil || len(nets) == 0 {
		t.Fatal("no home network", err)
	}
	if err = os.MkdirAll(f.home, 0700); err != nil {
		t.Fatal(err)
	}
	if err = (preflight.Settings{Format: 2, Network: nets[0], Port: 25565}).SaveConnection(f.home, true); err != nil {
		t.Fatal(err)
	}
	made, err := handleValheim(f.home, "save", trialText(t, valheimRequest{Profile: valheimProfile{Name: "Harbor QA", Network: "lan"}}))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(f.home, "Valheim")
	session := func(p valheimProfile) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestValheimWorkerChild$")
		cmd.Env = append(os.Environ(), "GH_VALHEIM_WORKER=1")
		cmd.Stdin = strings.NewReader(trialText(t, valheimRequest{Profile: p, Password: rand.Text()[:12]}))
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_CONSOLE}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		until := func(what string) {
			t.Helper()
			for range 300 {
				if s := valheimStatus(root); s.ID == p.ID && s.Status == what {
					return
				} else if strings.HasPrefix(s.Status, "Could") {
					t.Fatal(s.Status)
				}
				time.Sleep(time.Second)
			}
			t.Fatal("no ", what, valheimStatus(root))
		}
		// Whatever goes wrong, the server is asked to stop.
		defer func() { os.WriteFile(filepath.Join(root, "stop"), nil, 0600); cmd.Wait() }()
		until("Running")
		if w := f.worldNamed("valheim", p.Name); w.Status != "running" {
			t.Fatal("status while running", w.Status)
		}
		t.Log("running", p.Name)
		os.WriteFile(filepath.Join(root, "stop"), nil, 0600)
		until("Stopped")
		t.Log("stopped", p.Name)
	}
	session(*made.(*valheimProfile))
	w := f.worldNamed("valheim", "Harbor QA")
	if w.Status != "" || len(w.Copies) != 1 || w.Copies[0].Kind != "good" {
		t.Fatal("no good copy after a clean stop", w)
	}
	q := backupsRequest{Game: "valheim", World: w.ID, Copy: w.Copies[0].ID, Drive: "X:"}
	if err = f.call("export", q); err != nil {
		t.Fatal(err)
	}
	if err = os.RemoveAll(filepath.Join(root, w.ID)); err != nil { // The original is lost.
		t.Fatal(err)
	}
	saved, _ := os.ReadDir(filepath.Join(f.drive, driveFolder))
	if err = f.call("import", backupsRequest{Drive: "X:", Folder: saved[0].Name(), Name: "Harbor QA restored"}); err != nil {
		t.Fatal(err)
	}
	session(f.worldNamed("valheim", "Harbor QA restored").profile.(valheimProfile))
}

// Lists the real drives this PC would offer. Reads only.
func TestRealDrives(t *testing.T) {
	home, err := preflight.Home()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range listDrives(home) {
		t.Log(d.ID, d.Label, d.Free>>30, "GB free")
	}
}
