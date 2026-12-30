package main

import (
	"bufio"
	"encoding/json"
	"golang.org/x/sys/windows"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"gameharbor/windows/internal/preflight"
)

func TestTerrariaPortAndConfig(t *testing.T) {
	p, e := terrariaPort(func(addr netip.Addr, p int) error {
		if addr != netip.IPv4Unspecified() {
			t.Fatal(addr)
		}
		if p == 7779 {
			return nil
		}
		return preflight.ErrBusy
	})
	if p != 7779 || e != nil {
		t.Fatal(p, e)
	}
	if _, e := terrariaPort(func(netip.Addr, int) error { return preflight.ErrBusy }); e == nil {
		t.Fatal("accepted busy ports")
	}
	q := terrariaRequest{Profile: terrariaProfile{ID: strings.Repeat("a", 32), Name: "Coral Cove", PendingCreation: true, Size: 2, Difficulty: 1, Players: 8}, Password: "SecretX1"}
	dir := t.TempDir()
	text, e := terrariaConfig(q, dir, p)
	if e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{"world=" + filepath.Join(dir, "harbor.wld"), "autocreate=2", "difficulty=1", "password=SecretX1", "maxplayers=8", "port=7779", "upnp=0"} {
		if !strings.Contains(text, want+"\r\n") {
			t.Error(want)
		}
	}
	for _, pass := range []string{"", "bad", "passw0rd\r\nupnp=1", "passw0rd=more"} {
		q.Password = pass
		if _, e := terrariaConfig(q, dir, p); e == nil {
			t.Fatal("invalid password accepted")
		}
	}
}

func TestTerrariaSteam(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "common", "Terraria", "TerrariaServer.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if terrariaInstall(root) != "" {
		t.Fatal("accepted missing manifest")
	}
	data := []byte(`"appid" "105600"
 "installdir" "Terraria"
 "StateFlags" "4"`)
	if err := os.WriteFile(filepath.Join(root, "appmanifest_105600.acf"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if terrariaInstall(root) != exe {
		t.Fatal("valid install not found")
	}
}

func TestTerrariaChild(t *testing.T) {
	addr := os.Getenv("HARBOR_TEST_TERRA_CHILD")
	if addr == "" {
		return
	}
	listener, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	scan := bufio.NewScanner(os.Stdin)
	for _, cmd := range []string{"save", "exit"} {
		if !scan.Scan() || scan.Text() != cmd {
			t.Fatal(cmd)
		}
	}
}

func TestTerrariaSupervise(t *testing.T) {
	// Isolate the console-owning test from the test runner and terminal.
	if os.Getenv("HARBOR_TERRA_CONTROLLER") != "1" {
		helper := exec.Command(os.Args[0], "-test.run=^TestTerrariaSupervise$")
		helper.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		helper.Env = append(os.Environ(), "HARBOR_TERRA_CONTROLLER=1")
		if out, e := helper.CombinedOutput(); e != nil {
			t.Fatalf("controller failed %v: %s", e, out)
		}
		return
	}

	windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole").Call()
	addr := netip.MustParseAddr("127.0.0.1")
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if terrariaListening(os.Getpid()+1, port, addr) || !terrariaListening(os.Getpid(), port, addr) {
		ln.Close()
		t.Fatal("listener ownership check failed")
	}
	ln.Close()
	root := t.TempDir()
	conf := filepath.Join(root, "launch.txt")
	if err := os.WriteFile(conf, nil, 0600); err != nil {
		t.Fatal(err)
	}
	lock, err := valheimLock(root)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestTerrariaChild$")
	t.Setenv("HARBOR_TEST_TERRA_CHILD", "127.0.0.1:"+strconv.Itoa(port))
	cmd.Dir = root
	proc, e := terraStart(cmd, lock)
	if e != nil {
		t.Fatal(e)
	}
	defer proc.Kill()
	done := make(chan struct{})
	terra.Lock()
	terra.current = terrariaSession{terrariaState: terrariaState{Active: true}, done: done, pid: proc.Pid, ip: addr, port: port}
	terra.Unlock()
	go superviseTerraria(proc, root, root, conf, lock)
	a := &app{home: root}
	deadline := time.Now().Add(8 * time.Second)
	for {
		if room, ok := a.terrariaRoom(); ok {
			if room.Address != "127.0.0.1:"+strconv.Itoa(port) {
				t.Fatal(room)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("listener did not register")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(conf); !os.IsNotExist(err) {
		t.Fatal("password file remains")
	}
	for _, action := range []string{"save", "stop"} {
		if _, err := a.terraria(action, ""); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("did not close")
	}
	if _, ok := a.terrariaRoom(); ok {
		t.Fatal("stopped room remains")
	}
	state, _ := a.terraria("status", "")
	if state.(terrariaState).Status != "Stopped." {
		t.Fatal(state)
	}
}
func TestTerrariaProfileReload(t *testing.T) {
	p := terrariaProfile{ID: strings.Repeat("b", 32), Name: "Test World", Size: 3, Difficulty: 1, Players: 6}
	dir := filepath.Join(t.TempDir(), p.ID)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeValheim(filepath.Join(dir, "profile.json"), p); err != nil {
		t.Fatal(err)
	}
	if out, ok := terraProfile(dir); !ok || out != p {
		t.Fatal(out, ok)
	}
}

func TestTerrariaProfilesAndBackups(t *testing.T) {
	a := &app{home: t.TempDir()}
	q := terrariaRequest{Profile: terrariaProfile{Name: "Coral", Size: 2, Difficulty: 1, Players: 4, Seed: "42", Message: "Welcome!"}, Password: "SecretABC"}
	run := func(action string) (any, error) { data, _ := json.Marshal(q); return a.terraria(action, string(data)) }
	must := func(action string) any {
		t.Helper()
		v, e := run(action)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	q.Profile = must("profile").(terrariaProfile)
	dir := filepath.Join(a.home, "Terraria", q.Profile.ID)
	data, e := os.ReadFile(filepath.Join(dir, "profile.json"))
	if e != nil || strings.Contains(string(data), q.Password) {
		t.Fatal("profile contains secret", e)
	}
	text, e := terrariaConfig(q, dir, 7777)
	if e != nil || !strings.Contains(text, "seed=42\r\n") || !strings.Contains(text, "motd=Welcome!\r\n") {
		t.Fatal("missing settings", e)
	}
	q.Profile.Message = "Welcome\nupnp=1"
	if _, e := run("profile"); e == nil {
		t.Fatal("injection")
	}
	q.Profile.Message = "Welcome"
	q.Profile.Players = 6
	must("profile")
	world := filepath.Join(dir, "harbor.wld")
	write := func(path, text string) {
		if e := os.WriteFile(path, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(world, "original")
	must("backup")
	backups := must("details").(map[string]any)["backups"].([]string)
	if len(backups) != 1 {
		t.Fatal(backups)
	}
	write(world, "newer")
	q.Backup, q.CopyName = backups[0], "Copy"
	clone := must("restore").(terrariaProfile)
	got, _ := os.ReadFile(filepath.Join(a.home, "Terraria", clone.ID, "harbor.wld"))
	prior, _ := os.ReadFile(world)
	if string(got) != "original" || string(prior) != "newer" || clone.Players != 6 {
		t.Fatal("wrong restoration")
	}
	write(filepath.Join(dir, "snapshots", q.Backup), "tamper")
	if _, e := run("restore"); e == nil {
		t.Fatal("accepted modified backup")
	}
	q.Backup = "../harbor.wld"
	if _, e := run("restore"); e == nil {
		t.Fatal("accepted traversal")
	}
	count := func(kind string) (n int) {
		for _, name := range terraBackups(dir) {
			if strings.HasPrefix(name, kind) {
				n++
			}
		}
		return n
	}
	save := func(kind, text string) {
		t.Helper()
		write(world, text)
		if e := backupTerraWorld(dir, kind); e != nil {
			t.Fatal(e)
		}
		time.Sleep(time.Millisecond)
	}
	for i := range 9 {
		save("auto", "session"+strconv.Itoa(i))
		save("auto", "session"+strconv.Itoa(i)) // Unchanged, so no second copy.
	}
	for i := range 9 {
		save("start", "crash"+strconv.Itoa(i))
	}
	if count("auto") != 6 || count("start") != 3 || count("manual") != 1 {
		t.Fatal("retention", terraBackups(dir))
	}
	save("auto", "crash8") // It loaded and stopped cleanly after all.
	if count("auto") != 6 || count("start") != 2 {
		t.Fatal("promotion", terraBackups(dir))
	}
}
func TestTerrariaWorkshopProfiles(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "workshop", "content", "1281930", "123", "2025.10")
	if e := os.MkdirAll(path, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(path, "Magic.tmod"), []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	if files := terraWorkshopFiles(root); files["123"] != "Magic" {
		t.Fatal(files)
	}
	p := terrariaProfile{ID: strings.Repeat("3", 32), Name: "Mods", Players: 4, Size: 1, Modded: true, Mods: "123,456"}
	if !p.valid() {
		t.Fatal(p)
	}
	if _, e := terrariaConfig(terrariaRequest{Profile: p, Password: "SecretABC"}, root, 7777); e == nil {
		t.Fatal("modded vanilla launch")
	}
	for _, id := range []string{"123,123", "123,../", "1234\nupnp=1"} {
		p.Mods = id
		if p.valid() {
			t.Fatal("invalid IDs")
		}
	}
}

func TestTerrariaMissingWorld(t *testing.T) {
	a := &app{home: t.TempDir()}
	q := terrariaRequest{Profile: terrariaProfile{Name: "Draft", Size: 1, Players: 6}, Password: strings.Repeat("A", 10)}
	save := func() terrariaProfile {
		b, _ := json.Marshal(q)
		value, e := a.terraria("profile", string(b))
		if e != nil {
			t.Fatal(e)
		}
		return value.(terrariaProfile)
	}
	q.Profile = save()
	dir := filepath.Join(a.home, "Terraria", q.Profile.ID)
	config := func(wantErr, generate bool) {
		t.Helper()
		got, e := terrariaConfig(q, dir, 7777)
		if (e != nil) != wantErr || strings.Contains(got, "autocreate=") != generate {
			t.Fatal("generation policy", e)
		}
	}
	config(false, true)
	// A legacy profile has no creation permission, including after editing settings.
	q.Profile.PendingCreation = false
	if err := writeValheim(filepath.Join(dir, "profile.json"), q.Profile); err != nil {
		t.Fatal(err)
	}
	q.Profile.PendingCreation = true
	q.Profile = save()
	config(true, false)
	world := filepath.Join(dir, "harbor.wld")
	if e := os.WriteFile(world, []byte("saved"), 0600); e != nil {
		t.Fatal(e)
	}
	config(false, false)
	if e := backupTerraWorld(dir, "manual"); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(world); e != nil {
		t.Fatal(e)
	}
	config(true, false)
	// Snapshot history takes precedence even over a stale draft marker.
	q.Profile.PendingCreation = true
	if e := writeValheim(filepath.Join(dir, "profile.json"), q.Profile); e != nil {
		t.Fatal(e)
	}
	q.Profile = save()
	config(true, false)
}
