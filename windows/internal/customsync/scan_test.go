package customsync

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func scanFixture(t *testing.T, members ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, member := range members {
		w, err := z.Create(member)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte("example")); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func scanWrite(t *testing.T, dir, name string, b []byte) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func scanFails(t *testing.T, dir string) {
	t.Helper()
	if got, err := Scan(t.Context(), dir); err == nil || got != nil {
		t.Fatalf("unexpected scan %v, %v", got, err)
	}
}

func TestScanInventory(t *testing.T) {
	dir := t.TempDir()
	var want []File
	for _, name := range []string{"z.jar", "[Fabric] A-1.0+build.jar"} {
		b := scanFixture(t, name+".class")
		scanWrite(t, dir, name, b)
		want = append(want, File{Name: name, SHA512: fmt.Sprintf("%x", sha512.Sum512(b)), SHA1: fmt.Sprintf("%x", sha1.Sum(b)), Size: int64(len(b))})
	}
	slices.Reverse(want)
	scanWrite(t, dir, "bad.jar.disabled", []byte("disabled"))
	scanWrite(t, dir, ".index/mod.pw.toml", nil)
	for range 2 {
		got, err := Scan(t.Context(), dir)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("scan %v, %v", got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := Scan(ctx, dir); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatal(got, err)
	}
}

func TestScanRefusesPartialInventory(t *testing.T) {
	valid := scanFixture(t, "A.class")
	b := scanFixture(t, "B.class")
	badHeader := bytes.Clone(b)
	badHeader[0] = 'X'
	scanFails(t, t.TempDir())
	for name, data := range map[string][]byte{
		"badheader.jar": badHeader, "duplicate.jar": scanFixture(t, "a", "a"),
		"invalid.jar": []byte("incomplete"), "empty.jar": nil, "truncated.jar": b[:len(b)-10],
		"unsafe.jar": scanFixture(t, "../escape"), "copy.jar": valid,
		"CON.jar": b, ".hidden.jar": b, "1.20/nested.jar": b, "legacy.zip": b, "mod_list.json": nil,
		"other.jar.part": b, "unfinished.JAR": b,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			scanWrite(t, dir, "a.jar", valid)
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				if name == "CON.jar" {
					t.Skip(err)
				}
				t.Fatal(err)
			}
			scanFails(t, dir)
		})
	}
	t.Run("case collision", func(t *testing.T) {
		dir := t.TempDir()
		scanWrite(t, dir, "a.jar", valid)
		if _, err := os.Stat(filepath.Join(dir, "A.jar")); err == nil {
			t.Skip("case insensitive")
		}
		scanWrite(t, dir, "A.jar", b)
		scanFails(t, dir)
	})
}

func TestScanLinks(t *testing.T) {
	base := t.TempDir()
	scanWrite(t, base, "mods/one.jar", scanFixture(t, "X.class"))
	for _, kind := range []string{"hardlink", "symlink", "root", "ancestor"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(base, "mods", "one.jar")
			var err error
			switch kind {
			case "hardlink":
				err = os.Link(target, filepath.Join(dir, "one.jar"))

			case "symlink":
				err = os.Symlink(target, filepath.Join(dir, "one.jar"))
			case "root":
				dir = filepath.Join(dir, "mods")
				err = os.Symlink(filepath.Join(base, "mods"), dir)
			case "ancestor":
				err = os.Symlink(base, filepath.Join(dir, "link"))
				dir = filepath.Join(dir, "link", "mods")
			}
			if err != nil {
				t.Skip(err)
			}
			scanFails(t, dir)
		})
	}
}

func TestScanLimits(t *testing.T) {
	dir := t.TempDir()
	scanWrite(t, dir, "big.jar", nil)
	if err := os.Truncate(filepath.Join(dir, "big.jar"), (256<<20)+1); err != nil {
		t.Fatal(err)
	}
	if got, err := Scan(t.Context(), dir); got != nil || err != scanLimit {
		t.Fatal(got, err)
	}
}

func TestScanCountLimit(t *testing.T) {
	dir := t.TempDir()
	for i := range 501 {
		scanWrite(t, dir, fmt.Sprintf("%d.jar", i), []byte("x"))
	}
	if got, err := Scan(t.Context(), dir); got != nil || err != scanLimit {
		t.Fatal(got, err)
	}
}

func TestScanRejectsReplacement(t *testing.T) {
	dir := t.TempDir()
	scanWrite(t, dir, "a.jar", scanFixture(t, "A.class"))
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	before, err := scanList(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "a.jar"), filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	scanWrite(t, dir, "a.jar", scanFixture(t, "B.class"))
	if _, err := scanJar(t.Context(), root, "a.jar", before.entries["a.jar"], make([]byte, 1024)); err != scanChanged {
		t.Fatal(err)
	}
}

func TestStagedLabel(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("fabric.mod.json")
	w.Write([]byte(`{"id":"example-mod"}`))
	z.Close()
	dir := t.TempDir()
	name := fmt.Sprintf("%x.jar", sha512.Sum512(b.Bytes()))
	scanWrite(t, dir, name, b.Bytes())
	files, err := Scan(t.Context(), dir)
	if err != nil || files[0].Name != "example-mod ("+name[:12]+"…)" {
		t.Fatal(files, err)
	}
}
