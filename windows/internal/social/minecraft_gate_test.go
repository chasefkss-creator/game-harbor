package social

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func javaHello(host string, state byte) []byte {
	data := binary.AppendUvarint([]byte{0}, 754)
	data = binary.AppendUvarint(data, uint64(len(host)))
	data = append(data, host...)
	data = append(data, 0x63, 0xdd, state)
	return append(binary.AppendUvarint(nil, uint64(len(data))), data...)
}

func TestMinecraftAddress(t *testing.T) {
	for _, public := range []bool{false, true} {
		if public && runtime.GOOS != "linux" {
			continue
		}
		t.Run(map[bool]string{false: "private", true: "public"}[public], func(t *testing.T) {
			s, e := StartMinecraftService(t.TempDir(), "127.0.0.1:0", "", "", public, "127.0.0.1:0", "play.example.org")
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			game, e := net.Listen("tcp4", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			defer game.Close()
			var calls atomic.Int32
			go func() {
				for {
					sock, err := game.Accept()
					if err != nil {
						return
					}
					calls.Add(1)
					go func() { defer sock.Close(); io.Copy(sock, sock) }()
				}
			}()
			r := Room{Game: "Minecraft", Session: "trusted", Address: game.Addr().String()}
			var live atomic.Bool
			c := &Client{checks: guestChecks{off: true}, Home: t.TempDir(), MinecraftRunning: func(actual Room, anyone bool) bool { return !anyone && live.Load() && actual == r }}
			defer c.Close()
			v := must(t, c, Request{Op: "register", Key: s.Code, Name: "alex"}, r)
			if !v.MinecraftSharing {
				t.Fatal("capability missing")
			}
			q := Request{Op: "shareMinecraft", Room: Room{Session: "trusted", Address: "127.0.0.1:9"}}
			if _, err := c.Handle(q, []Room{r}); err == nil {
				t.Fatal("unrestricted world")
			}
			live.Store(true)
			v = must(t, c, q, r)
			name, _, e := net.SplitHostPort(v.MinecraftAddress)
			if e != nil || !strings.HasSuffix(name, ".play.example.org") {
				t.Fatal(v.MinecraftAddress, e)
			}
			dial := func(data []byte, ok bool) net.Conn {
				t.Helper()
				sock, e := net.Dial("tcp4", s.gate.Addr().String())
				if e != nil {
					t.Fatal(e)
				}
				t.Cleanup(func() { sock.Close() })
				sock.SetDeadline(time.Now().Add(4 * time.Second))
				sock.Write(data[:1])
				sock.Write(data[1:])
				got := make([]byte, len(data))
				n, err := io.ReadFull(sock, got)
				if ok && (err != nil || !bytes.Equal(data, got)) {
					t.Fatalf("echo %x, %v", got, err)
				}
				if !ok && (n != 0 || err == nil || isTimeoutMC(err)) {
					t.Fatal("unexpected access")
				}
				return sock
			}
			dial(javaHello("unknown.play.example.org", 1), false)
			dial([]byte{255, 255, 1}, false)
			first := dial(append(javaHello(name+"\x00FML2\x00", 2), 1, 0), true)
			second := dial(javaHello(name, 1), true)
			third := dial(javaHello(name, 2), true)
			fourth := dial(javaHello(name, 2), true)
			dial(javaHello(name, 2), false)
			if calls.Load() != 4 {
				t.Fatal(calls.Load())
			}
			must(t, c, Request{Op: "stopSharing"}, r)
			for _, sock := range []net.Conn{first, second, third, fourth} {
				if _, err := sock.Read(make([]byte, 1)); err == nil || isTimeoutMC(err) {
					t.Fatal("still connected", err)
				}
			}
			dial(javaHello(name, 2), false)
			if calls.Load() != 4 {
				t.Fatal("stale address")
			}
			next := must(t, c, q, r)
			if next.MinecraftAddress == v.MinecraftAddress {
				t.Fatal("address reused")
			}
			live.Store(false)
			if must(t, c, Request{Op: "poll"}, r).MinecraftAddress != "" {
				t.Fatal("world stopped")
			}
			c.MinecraftRunning = func(actual Room, anyone bool) bool { return actual == r && anyone }
			if _, err := c.Handle(q, []Room{r}); err == nil {
				t.Fatal("restricted consent exposed an unrestricted world")
			}
			q.Op = "sharePublicMinecraft"
			open := must(t, c, q, r)
			if !open.GuestAnyone || open.GuestUntil <= time.Now().Unix() {
				t.Fatal("public access or deadline missing")
			}
			name, _, e = net.SplitHostPort(open.MinecraftAddress)
			if e != nil {
				t.Fatal(e)
			}
			dial(javaHello(name, 2), true)
			must(t, c, Request{Op: "stopSharing"}, r)
		})
	}
}
func isTimeoutMC(err error) bool { e, ok := err.(net.Error); return ok && e.Timeout() }

// Opt in only with a local QA server. Read a real Java status through the
// gateway without a guest account, DNS changes or a public listener.
func TestMinecraftLiveStatus(t *testing.T) {
	port := os.Getenv("HARBOR_QA_JAVA_PORT")
	if port == "" || runtime.GOOS != "linux" {
		t.Skip("set HARBOR_QA_JAVA_PORT for a local Java 1.16.5 test server")
	}
	s, e := StartMinecraftService(t.TempDir(), "127.0.0.1:0", "", "", true, "127.0.0.1:0", "play.example.org")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	r := Room{Game: "Minecraft", Session: "test", Address: net.JoinHostPort("127.0.0.1", port)}
	c := &Client{checks: guestChecks{off: true}, Home: t.TempDir(), MinecraftRunning: func(actual Room, anyone bool) bool { return !anyone && actual == r }}
	defer c.Close()
	must(t, c, Request{Op: "register", Key: s.Code, Name: "alex"}, r)
	v := must(t, c, Request{Op: "shareMinecraft", Room: r}, r)
	name, _, e := net.SplitHostPort(v.MinecraftAddress)
	if e != nil {
		t.Fatal(e)
	}
	sock, e := net.Dial("tcp4", s.gate.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer sock.Close()
	sock.SetDeadline(time.Now().Add(10 * time.Second))
	if _, e = sock.Write(append(javaHello(name, 1), 1, 0)); e != nil {
		t.Fatal(e)
	}
	buf := bufio.NewReader(sock)
	size, e := binary.ReadUvarint(buf)
	if e != nil || size > 1<<20 {
		t.Fatal(size, e)
	}
	id, e := binary.ReadUvarint(buf)
	if e != nil || id != 0 {
		t.Fatal(id, e)
	}
	n, e := binary.ReadUvarint(buf)
	if e != nil || n > size {
		t.Fatal(n, e)
	}
	data := make([]byte, n)
	if _, e = io.ReadFull(buf, data); e != nil {
		t.Fatal(e)
	}
	var status struct {
		Version struct {
			Protocol int
			Name     string
		}
		ForgeData struct {
			FMLNetworkVersion int
			Mods              []json.RawMessage
		}
	}
	if e = json.Unmarshal(data, &status); e != nil {
		t.Fatal(e)
	}
	t.Log(status.Version, status.ForgeData.FMLNetworkVersion, len(status.ForgeData.Mods))
	if status.Version.Protocol != 754 || status.ForgeData.FMLNetworkVersion != 2 || len(status.ForgeData.Mods) < 132 {
		t.Fatal("expected Crazy Craft Forge status")
	}
}
