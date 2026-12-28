package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestValheimProfile(t *testing.T) {
	dir := t.TempDir()
	value, err := handleValheim(dir, "save", `{"Profile":{"Name":"Viking home","Network":"crossplay","Hours":2},"Password":"private123"}`)
	if err != nil {
		t.Fatal(err)
	}
	profile := value.(*valheimProfile)
	raw, err := os.ReadFile(filepath.Join(dir, "Valheim", profile.ID, "profile.json"))
	if err != nil || strings.Contains(string(raw), "private123") {
		t.Fatal("password leaked or no profile", err)
	}
	var saved valheimProfile
	if json.Unmarshal(raw, &saved) != nil || saved != *profile {
		t.Fatal("profile mismatch")
	}
	req := valheimRequest{Profile: saved}
	if checkValheimPassword(req) == nil {
		t.Fatal("no password for crossplay")
	}
	req.Password = "private123"
	if checkValheimPassword(req) != nil {
		t.Fatal("valid password rejected")
	}
	args := valheimArgs(dir, req, 2458)
	for _, expected := range []string{"-crossplay", dir, "2458", "Viking home", "private123"} {
		if !slices.Contains(args, expected) {
			t.Fatal("missing", expected)
		}
	}
	req.Profile.Network = "lan"
	req.Password = ""
	args = valheimArgs(dir, req, 2456)
	if slices.Contains(args, "-crossplay") || slices.Contains(args, "-password") {
		t.Fatal("unexpected crossplay flags")
	}
	if _, err := handleValheim(dir, "save", `{"Profile":{"ID":"../other","Name":"bad","Network":"lan"}}`); err == nil {
		t.Fatal("unsafe profile accepted")
	}
	lock, err := valheimLock(filepath.Join(dir, "Valheim"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if l, err := valheimLock(filepath.Join(dir, "Valheim")); err == nil {
		l.Close()
		t.Fatal("allowed overlapping workers")
	}
}
