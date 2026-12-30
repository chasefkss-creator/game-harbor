package social

import (
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestGameProcess is not a test: TestCustomRealProcess runs it as the server.
func TestGameProcess(t *testing.T) {
	if os.Getenv("HARBOR_TEST_GAME") == "" {
		t.Skip("helper")
	}
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	u, e := net.ListenUDP("udp4", &net.UDPAddr{Port: port}) // wildcard: reached over loopback
	if e != nil {
		t.Fatal(e)
	}
	fmt.Printf("port=%d\n", port)
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func() { fmt.Fprintf(c, "tcp%d:", port); io.Copy(c, c) }()
		}
	}()
	buf := make([]byte, 4096)
	for {
		n, from, e := u.ReadFromUDP(buf)
		if e != nil {
			return
		}
		u.WriteToUDP([]byte(fmt.Sprintf("udp%d:%s", port, buf[:n])), from)
	}
}

// The real system tables, a real separate program and its death.
func TestCustomRealProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestGameProcess$")
	cmd.Env = append(os.Environ(), "HARBOR_TEST_GAME=1")
	out, _ := cmd.StdoutPipe()
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	var port int
	if _, e := fmt.Fscanf(out, "port=%d\n", &port); e != nil {
		t.Fatal(e)
	}
	s := customService(t)
	c := &Client{Home: t.TempDir()}
	defer c.Close()
	must(t, c, Request{Op: "register", Name: "host1", Key: s.Code})
	maps := []GuestMapping{{Proto: "tcp", Port: port}, {Proto: "udp", Port: port}}
	found := false
	for _, l := range must(t, c, Request{Op: "findServers"}).LocalServers {
		if l.PID == cmd.Process.Pid {
			found = len(l.Ports) == 2 && l.Ports[0].Port == port && l.Ports[0].Refused == "" && strings.HasSuffix(l.Process, ".test")
		}
		if l.PID == os.Getpid() {
			for _, p := range l.Ports {
				if p.Refused == "" {
					t.Error("offers Game Harbor's own port", p)
				}
			}
		}
	}
	if !found {
		t.Fatal("server not found")
	}
	v := must(t, c, Request{Op: "shareCustom", Custom: &CustomRequest{Name: "x", PID: cmd.Process.Pid, Ports: maps, Confirm: true}}).Custom
	if target := c.sharing.custom.pin.targets[1]; target.Addr() != netip.MustParseAddr("127.0.0.1") {
		t.Fatal("wildcard target", target)
	}
	confirmNetwork(t, v.Page)
	p, e := joinShare(v)
	defer p.close()
	if e != nil {
		t.Fatal(e)
	}
	cmd.Process.Kill()
	p.cut(t, v, 5*time.Second)
	for end := time.Now().Add(5 * time.Second); must(t, c, Request{Op: "poll"}).Custom != nil; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("share outlived its server")
		}
	}
}

func TestParseProcNet(t *testing.T) {
	const data = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0200007F:1E61 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 111 1
   1: 0100007F:1E62 0100007F:1E61 01 00000000:00000000 00:00000000 00000000  1000        0 112 1
   2: 00000000000000000000000001000000:1E63 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 113 1
   3: garbage
`
	got, ids := parseProcNet(data, "tcp")
	if fmt.Sprint(got, ids) != "[{tcp 127.0.0.2 7777 0 } {tcp ::1 7779 0 }] [111 113]" {
		t.Fatal(got, ids)
	}
}

func BenchmarkLocalListeners(b *testing.B) {
	for b.Loop() {
		localListeners()
	}
}
