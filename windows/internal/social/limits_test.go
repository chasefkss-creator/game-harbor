package social

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestOneAddressCannotHoldEverySlot(t *testing.T) {
	s, err := Start(t.TempDir(), "127.0.0.1:0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	address := s.listener.Addr().String()
	var idle []net.Conn
	defer func() {
		for _, c := range idle {
			c.Close()
		}
	}()
	other := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 2)}, Timeout: time.Second}
	for range 120 {
		c, err := other.Dial("tcp4", address)
		if err != nil {
			t.Fatal(err)
		}
		idle = append(idle, c)
	}
	l, err := parse(s.Code)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := l.call(Request{Op: "register", Key: l.Token, Name: "alex", Device: "PC"}); err != nil || v.Me.Name != "alex" {
		t.Fatal("another player was locked out", err)
	}
}

func TestPollStaysSmall(t *testing.T) {
	h, err := openHub(t.TempDir(), "key")
	if err != nil {
		t.Fatal(err)
	}
	h.db.Users["alex"] = &account{Person: Person{Name: "alex"}, Relations: map[string]string{}, Muted: map[string]bool{}}
	h.db.Devices["device"] = device{Owner: "alex", ID: "one"}
	text := strings.Repeat("\U0001F30A", 500)
	for i := range 250 {
		thread := &Thread{ID: fmt.Sprint(i), Members: []string{"alex"}, Unread: map[string]int{}}
		for range 200 {
			thread.Messages = append(thread.Messages, Message{"alex", text, 1})
		}
		thread.Messages[199].Text = "latest"
		h.db.Threads[thread.ID] = thread
	}
	var v View
	h.view("device", &v, time.Now().Unix())
	raw, _ := json.Marshal(v)
	if len(raw) > 8<<20 {
		t.Fatalf("poll is %d MiB", len(raw)>>20)
	}
	for _, thread := range v.Threads {
		if n := len(thread.Messages); n == 0 || thread.Messages[n-1].Text != "latest" {
			t.Fatal("lost the newest message")
		}
	}
	if len(h.db.Threads["0"].Messages) != 200 {
		t.Fatal("removed stored messages")
	}
}
