package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFriendProfiles(t *testing.T) {
	dir := t.TempDir()
	request := func(action, body string) []friendProfile {
		t.Helper()
		result, err := handleFriends(dir, action, body)
		if err != nil {
			t.Fatal(err)
		}
		return result.([]friendProfile)
	}
	if got := request("list", ""); len(got) != 0 {
		t.Fatal("unexpected initial profiles", got)
	}
	request("save", `{"Profile":{"Name":"Zoe","Player":"Zoe_1"}}`)
	request("save", `{"Profile":{"Name":" Chase ","Player":"PapaBoofC"}}`)
	for _, invalid := range []string{
		`{"Profile":{"Name":"Other","Player":"papaboofc"}}`,
		`{"Profile":{"Name":"Test","Player":"Alex,Steve"}}`,
		`{"Profile":{"Name":"Test","Player":"bad command"}}`,
		`{"Profile":{"Name":"","Player":"Alex"}}`,
	} {
		if _, err := handleFriends(dir, "save", invalid); err == nil {
			t.Fatal("accepted invalid friend", invalid)
		}
	}
	if got := request("list", ""); len(got) != 2 || got[0] != (friendProfile{"Chase", "PapaBoofC"}) {
		t.Fatal("incorrect saved profiles", got)
	}
	request("save", `{"Previous":{"Name":"Zoe","Player":"Zoe_1"},"Profile":{"Name":"Zoe","Player":"Zoe_2"}}`)
	if _, err := handleFriends(dir, "remove", `{"Previous":{"Name":"Zoe","Player":"Zoe_1"}}`); err == nil {
		t.Fatal("stale changes allowed")
	}
	got := request("remove", `{"Previous":{"Name":"Zoe","Player":"Zoe_2"}}`)
	if len(got) != 1 || got[0].Name != "Chase" {
		t.Fatal("incorrect remaining profiles", got)
	}
}

func TestCorruptFriendListPreserved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "friends.json")
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := handleFriends(dir, "save", `{"Profile":{"Name":"Alex","Player":"Alex"}}`); err == nil {
		t.Fatal("overwrote invalid file")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "broken" {
		t.Fatal("changed bad file", err)
	}
}
