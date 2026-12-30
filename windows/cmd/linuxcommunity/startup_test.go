package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Saved private logins keep these tests away from the public service.
func TestStartupNetworkCommand(t *testing.T) {
	pin := strings.Repeat("0", 64)
	for _, test := range []struct{ saved, want string }{
		{`{"Address":"192.168.1.20:18879","Pin":"` + pin + `","Token":"secret"}`, `{"Connection":"home","Public":false}`},
		{`{"Address":"203.0.113.9:18880","Pin":"` + pin + `","Token":"secret"}`, `{"Connection":"private","Public":false}`},
		{`{"Token":"secret"`, `{"error":"Unable to read the community login."}`},
	} {
		home := t.TempDir()
		if e := os.WriteFile(filepath.Join(home, "community-login.json"), []byte(test.saved), 0600); e != nil {
			t.Fatal(e)
		}
		var out bytes.Buffer
		if e := startupNetwork([]string{"-data", home}, &out); e != nil || strings.TrimSpace(out.String()) != test.want {
			t.Error(out.String(), e)
		}
		if files, _ := os.ReadDir(home); len(files) != 1 {
			t.Error("saved something")
		}
	}
	for _, args := range [][]string{nil, {"-data", ""}, {"-data", "x", "extra"}, {"-other"}} {
		var out bytes.Buffer
		if startupNetwork(args, &out) == nil || out.Len() != 0 {
			t.Error("accepted", args)
		}
	}
}
