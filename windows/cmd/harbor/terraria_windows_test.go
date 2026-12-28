package main

import (
	"bufio"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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
	q := terrariaRequest{terrariaProfile{strings.Repeat("a", 32), "Coral Cove", 2, 1, 8}, "SecretX1"}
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
	cmd.Env = append(os.Environ(), "HARBOR_TEST_TERRA_CHILD=127.0.0.1:"+strconv.Itoa(port))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	done := make(chan struct{})
	terra.Lock()
	terra.current = terrariaSession{terrariaState: terrariaState{Active: true}, stdin: stdin, done: done, pid: cmd.Process.Pid, ip: addr, port: port}
	terra.Unlock()
	go superviseTerraria(cmd, conf, lock)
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
	p := terrariaProfile{strings.Repeat("b", 32), "Test World", 3, 1, 6}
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
