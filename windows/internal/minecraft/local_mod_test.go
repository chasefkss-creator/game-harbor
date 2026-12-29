package minecraft

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalServerMod(t *testing.T) {
	var jar bytes.Buffer
	z := zip.NewWriter(&jar)
	f, _ := z.Create("fabric.mod.json")
	fmt.Fprint(f, `{"id":"localexample","environment":"*"}`)
	z.Close()
	b := jar.Bytes()
	hash := fmt.Sprintf("%x", sha512.Sum512(b))
	m := Mod{URL: "harbor-local:" + hash, SHA512: hash, Size: int64(len(b))}
	home := t.TempDir()
	cache := filepath.Join(home, "mod-cache")
	os.Mkdir(cache, 0700)
	for _, base := range []string{home, TrialRoot(home)} {
		dir := filepath.Join(base, "world-qa")
		mods := filepath.Join(dir, "mods")
		if err := os.MkdirAll(mods, 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(cache, hash+".jar")
		if err := os.WriteFile(file, bytes.Repeat([]byte{1}, len(b)), 0600); err != nil {
			t.Fatal(err)
		}
		if stageLocalMod(dir, mods, m) == nil {
			t.Fatal("bad hash")
		}
		if err := os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
		if err := stageLocalMod(dir, mods, m); err != nil {
			t.Fatal(err)
		}
	}
}

func TestModDescriptorNormalization(t *testing.T) {
	for _, side := range []string{"client", "server", "*", "invalid"} {
		var jar bytes.Buffer
		z := zip.NewWriter(&jar)
		f, _ := z.Create("fabric.mod.json")
		fmt.Fprintf(f, "\xef\xbb\xbf"+`{"id":"example","environment":"%s","description":"two
lines"}`, side)
		z.Close()
		b := jar.Bytes()
		if verifyMod(b, Mod{Size: int64(len(b)), SHA512: fmt.Sprintf("%x", sha512.Sum512(b))}) != (side == "server" || side == "*") {
			t.Fatal(side)
		}
	}
}
