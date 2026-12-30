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

func TestTerrariaRuntimePins(t *testing.T) {
	if xnaCab(nil) != nil || xnaCab(make([]byte, 7059456)) != nil {
		t.Fatal("accepted unverified installer")
	}
	dir := t.TempDir()
	if !missingXNA(dir, dir) {
		t.Fatal("empty folder has no XNA assemblies")
	}
	for name := range terrariaXNA {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("stub"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if missingXNA(dir, dir) {
		t.Fatal("local XNA assemblies were ignored")
	}
	if verifiedTerrariaDir(dir) {
		t.Fatal("unverified files must not be launched")
	}
}

func TestTerrariaRuntimeRepair(t *testing.T) {
	file := os.Getenv("GH_QA_TERRARIA_ARCHIVE")
	if file == "" || os.Getenv("GH_QA_TERRARIA_RUNTIME") != "1" {
		t.Skip("requires official server archive and Microsoft downloads")
	}
	home := t.TempDir()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	exe, err := unpackTerraria(home, f)
	if err != nil {
		t.Fatal(err)
	}
	if err = terrariaPrerequisites(exe); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(exe)
	// Simulate interrupted setup on a PC without Steam's local package.
	for _, name := range []string{"msvcr100.dll", "Microsoft.Xna.Framework.dll"} {
		if err = os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if installedTerraria(home) != exe {
		t.Fatal("interrupted dependency setup blocked repair")
	}
	terrariaLocalRuntime(dir, "")
	if err = terrariaPrerequisites(exe); err != nil || installedTerraria(home) != exe {
		t.Fatal("repair", err)
	}
	if err = os.WriteFile(filepath.Join(dir, "Microsoft.Xna.Framework.dll"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = installTerraria(home); err == nil {
		t.Fatal("repair accepted a modified assembly")
	}
}
