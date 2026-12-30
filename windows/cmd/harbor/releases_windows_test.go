package main

import "testing"

func TestPublicWindowsReleases(t *testing.T) {
	data := []byte(`[
 {"draft":false,"prerelease":true,"tag_name":"windows-host-v0.1.0-preview.18","assets":[{"name":"SHA256SUMS","size":50,"state":"uploaded"},{"name":"Game-Harbor-Lighthouse-Setup-x64.exe","size":1234,"state":"uploaded"}]},
 {"draft":true,"tag_name":"v0.1.0-preview.19","assets":[]},
 {"draft":false,"tag_name":"v0.1.0-preview.20","assets":[{"name":"Game-Harbor-Lighthouse-Setup-x64.exe","size":1234,"state":"uploaded"}]}
 ]`)
	tags, err := publicWindowsTags(data)
	if err != nil || len(tags) != 1 || tags[0] != "windows-host-v0.1.0-preview.18" || publicTag.MatchString("v1.0.0/other") {
		t.Fatal(tags, err)
	}
}

func TestReleaseNotices(t *testing.T) {
	home := t.TempDir()
	check := func(want string) {
		t.Helper()
		p, err := releaseNotices(home, "")
		if err != nil || p["channel"] != want {
			t.Fatal(p, err)
		}
	}
	check("off")
	for _, ch := range []string{"preview", "stable", "off"} {
		if _, err := releaseNotices(home, ch); err != nil {
			t.Fatal(err)
		}
		check(ch)
	}
	if _, err := releaseNotices(home, "other"); err == nil {
		t.Fatal("unexpected channel")
	}
}
