package social

import (
	"io"
	"net"
	"os"
	"testing"
	"time"
)

// Run TestCrossSystem on two machines. On the first set GH_CROSS_BIND to
// a private IP:0 and GH_CROSS_FILE to a new file in a private directory.
// Copy its contents securely to GH_CROSS_CODE on the second. Never supply
// a production code. For a separate disposable server, set GH_CROSS_CODE on both
// machines and GH_CROSS_RECEIVE=1 on the first instead of setting GH_CROSS_BIND.
func TestCrossSystem(t *testing.T) {
	bind, code := os.Getenv("GH_CROSS_BIND"), os.Getenv("GH_CROSS_CODE")
	if bind == "" && code == "" {
		t.Skip("two-machine test")
	}
	c := &Client{Home: t.TempDir()}
	defer c.Close()
	var rooms []Room
	wait := func(label string, ready func(Screen) bool) Screen {
		t.Helper()
		for end := time.Now().Add(50 * time.Second); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
			s := must(t, c, Request{Op: "poll"}, rooms...)
			if ready(s) {
				t.Log(label)
				return s
			}
		}
		t.Fatal("timeout waiting for", label)
		return Screen{}
	}
	const pack = "Fabulously Optimized 15.0.0"
	if bind != "" {
		s, err := Start(t.TempDir(), bind, "")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		code = s.Code
	}
	if bind != "" || os.Getenv("GH_CROSS_RECEIVE") == "1" {
		must(t, c, Request{Op: "register", Key: code, Name: "linux_test"})
		if bind != "" {
			file := os.Getenv("GH_CROSS_FILE")
			f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				t.Fatal(err)
			}
			defer os.Remove(file)
			_, err = f.WriteString(code)
			if closeErr := f.Close(); err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
		}
		wait("friend request", func(s Screen) bool { return len(s.Incoming) == 1 && s.Incoming[0] == "windows_test" })
		must(t, c, Request{Op: "accept", Target: "windows_test"})
		chat := wait("Windows chat", func(s Screen) bool {
			return len(s.Threads) == 1 && len(s.Threads[0].Messages) == 1 && s.Threads[0].Messages[0].Text == "Hello from Windows"
		}).Threads[0].ID
		must(t, c, Request{Op: "say", ID: chat, Text: "Hello from Linux"})
		i := wait("game invitation", func(s Screen) bool { return len(s.Invites) == 1 }).Invites[0]
		if i.Room.Address != "" || i.From != "windows_test" {
			t.Fatal("unexpected invitation")
		}
		r := must(t, c, Request{Op: "join", ID: i.ID}).Invites[0].Room
		if r.Game != "Minecraft" || r.Version != "26.3" || r.Pack != pack || !r.Relay {
			t.Fatal("incorrect game details")
		}
		conn, err := net.DialTimeout("tcp", r.Address, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(10 * time.Second))
		payload := secret()
		if _, err = io.WriteString(conn, payload); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, len(payload))
		if _, err = io.ReadFull(conn, b); err != nil || string(b) != payload {
			t.Fatal("relay", err)
		}
		t.Log("TCP round trip via Windows echo endpoint")
		must(t, c, Request{Op: "close", ID: i.ID})
		wait("Windows confirmed closure", func(s Screen) bool {
			return len(s.Threads[0].Messages) == 3 && s.Threads[0].Messages[2].Text == "Invite closed"
		})
		return
	}
	must(t, c, Request{Op: "register", Key: code, Name: "windows_test"})
	must(t, c, Request{Op: "request", Target: "linux_test"})
	wait("friend accepted", func(s Screen) bool { return len(s.Friends) == 1 && s.Friends[0].Name == "linux_test" })
	id := must(t, c, Request{Op: "chat", Target: "linux_test"}).Current
	must(t, c, Request{Op: "say", ID: id, Text: "Hello from Windows"})
	wait("Linux reply", func(s Screen) bool {
		return len(s.Threads) == 1 && len(s.Threads[0].Messages) == 2 && s.Threads[0].Messages[1].Text == "Hello from Linux"
	})
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(15 * time.Second))
		io.Copy(conn, conn)
	}()
	r := Room{Session: secret(), Game: "Minecraft", Version: "26.3", Pack: pack, Address: ln.Addr().String()}
	rooms = []Room{r}
	must(t, c, Request{Op: "invite", Target: "linux_test", Room: Room{Session: r.Session, Relay: true}}, r)
	wait("Linux accepted", func(s Screen) bool { return len(s.Invites) == 1 && s.Invites[0].Accepted })
	wait("Linux closed invite after echo", func(s Screen) bool { return len(s.Invites) == 0 })
	must(t, c, Request{Op: "say", ID: id, Text: "Invite closed"})
}
