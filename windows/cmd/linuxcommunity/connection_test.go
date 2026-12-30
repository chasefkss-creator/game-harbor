package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gameharbor/windows/internal/social"
)

func TestConnectionTestDoesNotWait(t *testing.T) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	address := ln.Addr().String()
	ln.Close()
	// A home login keeps this test away from the public service.
	home := t.TempDir()
	data, _ := json.Marshal(map[string]string{"Address": address, "Pin": strings.Repeat("0", 64), "Token": "t"})
	if e = os.WriteFile(filepath.Join(home, "community-login.json"), data, 0600); e != nil {
		t.Fatal(e)
	}
	c := &companion{client: social.Client{Home: home}}
	c.callMu.Lock() // a slow poll is in progress
	defer c.callMu.Unlock()
	r := httptest.NewRequest(http.MethodPost, "http://harbor/account", strings.NewReader(`{"Op":"testConnection"}`))
	r.Header.Set("Origin", "http://harbor")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Harbor", "key")
	w := httptest.NewRecorder()
	c.handler("harbor", "key").ServeHTTP(w, r)
	var s social.Screen
	if json.Unmarshal(w.Body.Bytes(), &s) != nil || s.Connection != "homedown" {
		t.Fatal(w.Code, w.Body)
	}
}

func TestLinuxPageKeepsConnectionText(t *testing.T) {
	page := script()
	if page == social.Script || strings.Contains(page, "Windows adds this player") {
		t.Fatal("the invitation wording was not adapted")
	}
	for _, text := range []string{
		"Connecting through Game Harbor…",
		"Open the game and join using the details below. Keep Game Harbor open.",
		"Connected through Game Harbor. Check your game to finish joining.",
		"Game Harbor is busy. Try again in a minute.",
		"The monthly play limit has been reached. Try again next month.",
		"Can’t reach Game Harbor. Check your internet connection and try again.",
		"The server isn’t responding. Ask your friend to check that it’s running.",
		"This invitation has ended. Ask your friend for a new one.",
		"Checking your connection…",
		"Game Harbor is reachable. There’s room right now. Try joining.",
		"Game Harbor is reachable using the backup connection. Try joining.",
		"Game Harbor is reachable. Sign in and test again.",
		"Game Harbor couldn’t verify the connection. Check the date and time on this PC and try again.",
		"Game Harbor is reachable. Try joining to check whether there’s room.",
	} {
		if !strings.Contains(page, text) {
			t.Error("missing", text)
		}
	}
	// A test answer lists no worlds, which must not read as "no world is running".
	if !strings.Contains(boot, "'testConnection','gameStatus'].includes(q.Op))worlds") {
		t.Error("a connection test would change the world list")
	}
}
