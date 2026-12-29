package main

import (
	"strings"
	"testing"
)

func TestPackSessionFromHost(t *testing.T) {
	var c companion
	data := "{\"Rooms\":[{\"Game\":\"Minecraft\",\"Version\":\"26.3\",\"Session\":\"demo\",\"SyncCode\":\"GH1.1KVo5zza.TB8JallB.26.3.0.20.1." + strings.Repeat("a", 128) + "\"}]}"
	c.follow(strings.NewReader(data))
	if r := c.current(); len(r.Rooms) != 1 || !strings.HasPrefix(r.Rooms[0].Session, "GP1.") || len(r.Rooms[0].Session) > 64 {
		t.Fatal("missing receipt")
	}
}
