package main

import (
	"os"
	"strings"
	"testing"

	"gameharbor/windows/internal/customsync"
)

func TestCurseKey(t *testing.T) {
	const secret = "synthetic-key-for-tests"
	for _, tc := range []struct {
		value   string
		enabled bool
		want    string
		fails   bool
	}{
		{secret, false, "", false}, {secret + "\n", true, secret, false},
		{"", true, "", true}, {"synthetic key with spaces", true, "", true},
	} {
		t.Setenv(curseEnv, tc.value)
		got, err := curseKey(tc.enabled)
		if got != tc.want || (err != nil) != tc.fails {
			t.Fatalf("enabled %t: unexpected result, error %v", tc.enabled, err)
		}
		if err != nil && strings.Contains(err.Error(), "synthetic") {
			t.Fatal("error contains the key")
		}
		if _, present := os.LookupEnv(curseEnv); present {
			t.Fatal("key left in the environment")
		}
	}
}

func TestPrintReportListsEveryFile(t *testing.T) {
	var b strings.Builder
	printReport(&b, customsync.Report{Incomplete: true, Outcomes: []customsync.Outcome{
		{File: customsync.File{Name: "ok.jar"}, State: customsync.StateVerified, Reason: "Exact release."},
		{File: customsync.File{Name: "manual.jar", Size: 42, SHA512: "abc123"}, State: customsync.StateManual, Reason: "Download it.",
			Filename: "published.jar", Page: "https://www.curseforge.com/minecraft/mc-mods/example/files/5"},
		{File: customsync.File{Name: "odd\x1b[2J.jar", Size: 7, SHA512: "def456"}, State: customsync.StateUnknown, Reason: "Not found."},
	}})
	out := b.String()
	for _, want := range []string{`[verified] "ok.jar"`, `[manual required] "manual.jar"`, "files/5", `"published.jar"`, "42 bytes", "abc123",
		"[unknown]", "def456", "Checked 3 mods: 1 verified, 0 server-only, 1 manual required, 1 unknown, 0 conflicts.", "did not finish"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Error("printed a terminal escape")
	}
}
