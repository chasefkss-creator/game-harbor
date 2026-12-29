package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Exercise the dashboard callback without credentials, installed games, or a network.
func TestProfileCheckFromDashboard(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	dir := filepath.Join(root, "PrismLauncher", "instances", "sample")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"instance.cfg":  "name=Sample",
		"mmc-pack.json": "{\"components\":[{\"uid\":\"net.minecraft\",\"version\":\"1.20.1\"},{\"uid\":\"net.minecraftforge\",\"version\":\"47.2.17\"}]}",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := app{home: t.TempDir()}
	type item struct{ ID, Version, Loader, LoaderVersion string }
	type result struct {
		Profiles []item
		Selected item
		State    string
	}
	check := func(profile string) result {
		t.Helper()
		data, _ := json.Marshal(map[string]string{"Profile": profile})
		done := make(chan string, 1)
		err := a.communityCall(request{Action: "profileCheck", ID: "1", Players: string(data)}, func(js string) { done <- js })
		if err != nil {
			t.Fatal(err)
		}
		select {
		case js := <-done:
			const prefix = "communityReply(1,true,"
			var out result
			if !strings.HasPrefix(js, prefix) || json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(js, prefix), ")")), &out) != nil {
				t.Fatal("invalid dashboard response")
			}
			return out
		case <-time.After(5 * time.Second):
			t.Fatal("no response")
		}
		return result{}
	}
	list := check("")
	if len(list.Profiles) != 1 || list.Profiles[0].ID == "" {
		t.Fatal("no local choice")
	}
	r := check(list.Profiles[0].ID)
	if r.Selected.Loader != "forge" || r.Selected.LoaderVersion != "47.2.17" || r.Selected.Version != "1.20.1" || r.State == "match" {
		t.Fatal(r)
	}
	if files, err := os.ReadDir(a.home); err != nil || len(files) != 0 {
		t.Fatal("a local check changed community data")
	}
}
