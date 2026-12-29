package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsInterop(t *testing.T) {
	dir := os.Getenv("GH_EXPORT_INTEROP")
	if dir == "" {
		t.Skip()
	}
	raw, e := os.ReadFile(filepath.Join(dir, "example.mrpack"))
	if e != nil {
		t.Fatal(e)
	}
	code, e := os.ReadFile(filepath.Join(dir, "code.txt"))
	if e != nil {
		t.Fatal(e)
	}
	p, e := customManifest(raw, string(code))
	if e != nil {
		t.Fatal(e)
	}
	defer p.cleanup()
	raw[len(raw)/2] ^= 1
	if _, e := customManifest(raw, string(code)); e == nil {
		t.Fatal("tamper accepted")
	}
}
