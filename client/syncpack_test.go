package main

import (
	"strings"
	"testing"

	"gameharbor.local/pack-helper/packcheck"
)

func TestSyncPackRoundTrip(t *testing.T) {
	entry := packcheck.Entry{Path: "mods/demo.jar", Downloads: []string{"https://cdn.modrinth.com/data/abcdefgh/versions/ijklmnop/demo.jar"}, Size: 30, Env: map[string]string{"client": "required", "server": "required"}}
	entry.Hashes.SHA1 = strings.Repeat("a", 40)
	entry.Hashes.SHA512 = strings.Repeat("b", 128)
	export := func(entries ...packcheck.Entry) ([]byte, string, error) {
		return packcheck.CustomArchive("1.21.1", "0.16.14", entries)
	}
	archive, code, err := export(entry)
	if err != nil {
		t.Fatal(err)
	}
	p, err := customManifest(archive, code)
	if err != nil || p.count != 1 || p.minecraft != "1.21.1" || p.fabric != "0.16.14" || p.downloads[0] != "demo.jar" {
		t.Fatalf("Pack Helper review failed: %v %+v", err, p)
	}
	archive[5] ^= 1
	if _, err := customManifest(archive, code); err == nil {
		t.Fatal("accepted modified archive")
	}
	if _, _, err := export(entry, entry); err == nil {
		t.Fatal("accepted duplicate")
	}
	for _, change := range []func(*packcheck.Entry){
		func(e *packcheck.Entry) { e.Path = "mods/../bad.jar" },
		func(e *packcheck.Entry) { e.Downloads = []string{"https://example.org/demo.jar"} },
		func(e *packcheck.Entry) { e.Env = map[string]string{"client": "unsupported"} },
		func(e *packcheck.Entry) { e.Hashes.SHA512 = "invalid" },
	} {
		bad := entry
		change(&bad)
		if _, _, err := export(bad); err == nil {
			t.Fatal("unsafe export")
		}
	}
}
