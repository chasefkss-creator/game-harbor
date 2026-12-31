package main

import (
	"io"
	"net"
	"testing"
)

func TestCurseKeyChannel(t *testing.T) {
	ours, theirs := net.Pipe()
	defer theirs.Close()
	replies := make(chan string, 1)
	go func() {
		var ask [1]byte
		for {
			if _, err := io.ReadFull(theirs, ask[:]); err != nil || ask[0] != 'K' {
				return
			}
			if _, err := io.WriteString(theirs, <-replies); err != nil {
				return
			}
		}
	}()
	key := curseKey(ours)
	// Saving, replacing and removing a key apply without a restart.
	for _, v := range []struct{ reply, want string }{
		{"\x00\x00", ""},
		{"\x00\x17synthetic-key-for-tests", "synthetic-key-for-tests"},
		{"\x00\x15another-synthetic-key", "another-synthetic-key"},
		{"\x00\x05short", ""},
		{"\x00\x15another-synthetic\r\nkey"[:23], ""},
		{"\x00\x00", ""},
	} {
		replies <- v.reply
		if got := key(); got != v.want {
			t.Fatalf("got %q, want %q", got, v.want)
		}
	}
	replies <- "\xff\xff"
	if key() != "" {
		t.Fatal("accepted an oversized reply")
	}
	if key() != "" {
		t.Fatal("reused a broken channel")
	}
}
