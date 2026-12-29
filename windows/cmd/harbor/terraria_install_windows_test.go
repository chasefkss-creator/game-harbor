package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerrariaInstallVerification(t *testing.T) {
	dir := t.TempDir()
	if _, err := unpackTerraria(dir, strings.NewReader("wrong")); err == nil {
		t.Fatal("corrupt download accepted")
	}
	if err := checkTerrariaRuntime(dir, dir); err == nil || !strings.Contains(err.Error(), "2010") {
		t.Fatal("missing CRT")
	}
	if file := os.Getenv("GH_QA_TERRARIA_ARCHIVE"); file != "" {
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		path, err := unpackTerraria(dir, f)
		if err != nil || installedTerraria(dir) != path {
			t.Fatal("install", err)
		}
		t.Log("Runtime preflight:", terrariaPrerequisites(path))
		if st, e := os.Stat(filepath.Join(filepath.Dir(path), "msvcr100.dll")); e == nil {
			t.Log("verified local Steam runtime", st.Size())
		}
		if err = os.WriteFile(filepath.Join(filepath.Dir(path), "unknown.dll"), []byte("extra"), 0600); err != nil || installedTerraria(dir) != "" {
			t.Fatal("extra dependency accepted")
		}
		if _, err = installTerraria(dir); err == nil {
			t.Fatal("overwrote unexpected files")
		}
	}
}
