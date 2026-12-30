package launcher

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type nativesTestEntry struct {
	name string
	data []byte
	mode fs.FileMode
}

func nativesTestJar(t *testing.T, entries ...nativesTestEntry) []byte {
	t.Helper()
	var raw bytes.Buffer
	w := zip.NewWriter(&raw)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		if entry.mode != 0 {
			header.SetMode(entry.mode)
		}
		f, err := w.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return raw.Bytes()
}

// nativesTestLibrary returns the smallest header accepted for a platform.
func nativesTestLibrary(platform, arch string) []byte {
	data := make([]byte, 96)
	if platform == "windows" {
		copy(data, "MZ")
		data[60] = 64
		copy(data[64:], "PE\x00\x00")
		machine := map[string]uint16{"386": 0x14c, "amd64": 0x8664, "arm64": 0xaa64}[arch]
		binary.LittleEndian.PutUint16(data[68:], machine)
		binary.LittleEndian.PutUint16(data[86:], 0x2000)
		return data
	}
	copy(data, "\x7fELF\x02\x01\x01")
	if arch == "386" {
		data[4] = 1
	}
	data[16] = 3
	data[18] = map[string]byte{"386": 3, "amd64": 62, "arm64": 183}[arch]
	return data
}

type nativesTestCache struct {
	t       *testing.T
	dir     string
	entries []string
}

// store caches data and returns its checksum and download object for name.
func (c *nativesTestCache) store(name string, data []byte) (string, string) {
	c.t.Helper()
	sum := fmt.Sprintf("%x", sha1.Sum(data))
	if err := os.WriteFile(filepath.Join(c.dir, sum+".jar"), data, 0600); err != nil {
		c.t.Fatal(err)
	}
	object := strings.Replace(launcherLibTestDownload(name), launcherLibTestSHA1, sum, 1)
	return sum, strings.Replace(object, `"size":1234`, fmt.Sprintf(`"size":%d`, len(data)), 1)
}

func (c *nativesTestCache) library(name string, data []byte) string {
	sum, object := c.store(name, data)
	c.entries = append(c.entries, fmt.Sprintf(`{"name":%q,"downloads":{"artifact":%s}}`, name, object))
	return filepath.Join(c.dir, sum+".jar")
}

func (c *nativesTestCache) legacy(name, platform, extra string, data []byte) string {
	classifier := "natives-" + platform
	sum, object := c.store(name+":"+classifier, data)
	c.entries = append(c.entries, fmt.Sprintf(`{"name":%q,"downloads":{"classifiers":{%q:%s}},"natives":{%q:%q}%s}`,
		name, classifier, object, platform, classifier, extra))
	return filepath.Join(c.dir, sum+".jar")
}

func (c *nativesTestCache) client() PreparedClient {
	sum, _ := c.store("test:client:1", []byte("client"))
	metadata := []byte(fmt.Sprintf(`{"id":"1.12.2","downloads":{"client":{"sha1":%q,"size":6}},"libraries":[%s]}`,
		sum, strings.Join(c.entries, ",")))
	return PreparedClient{
		metadata: metadata, VersionID: "1.12.2",
		MetadataPath: filepath.Join(c.dir, fmt.Sprintf("%x.json", sha1.Sum(metadata))),
		ClientPath:   filepath.Join(c.dir, sum+".jar"),
	}
}

// refuse expects an error and no leftover natives directory.
func (c *nativesTestCache) refuse(ctx context.Context, client PreparedClient, platform, want string) {
	c.t.Helper()
	got, err := PrepareClasspath(ctx, c.dir, client, platform, "amd64")
	if err == nil || !strings.Contains(err.Error(), want) {
		c.t.Errorf("got error %v, want %q", err, want)
	}
	if got.Entries != nil || got.NativesDir != "" {
		c.t.Errorf("returned %+v with an error", got)
	}
	left, err := filepath.Glob(filepath.Join(c.dir, "natives-*"))
	if err != nil || len(left) != 0 {
		c.t.Errorf("left behind %q, %v", left, err)
	}
}

func nativesTestFiles(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestPrepareClasspathLegacy(t *testing.T) {
	names := map[string][3]string{
		"linux":   {"liblwjgl64.so", "liblwjgl.so", "sub/libinput.so.1"},
		"windows": {"lwjgl64.dll", "lwjgl.dll", "sub/input.dll"},
	}
	for platform, name := range names {
		t.Run(platform, func(t *testing.T) {
			c := &nativesTestCache{t: t, dir: t.TempDir()}
			native := nativesTestLibrary(platform, "amd64")
			manifest := nativesTestEntry{name: "META-INF/MANIFEST.MF", data: []byte("x")}
			first := c.library("test:first:1", []byte("first"))
			c.legacy("test:lwjgl-platform:1", platform, `,"extract":{"exclude":["META-INF/","skip/"]}`, nativesTestJar(t,
				manifest,
				nativesTestEntry{name: name[0], data: native},
				nativesTestEntry{name: name[1], data: nativesTestLibrary(platform, "386")},
				nativesTestEntry{name: name[0] + ".sha1", data: []byte("note")},
				nativesTestEntry{name: "skip/" + name[0], data: native},
				nativesTestEntry{name: "Some$Class.class", data: []byte("class")}))
			c.legacy("test:input-platform:1", platform, "", nativesTestJar(t, manifest,
				nativesTestEntry{name: "sub/", mode: fs.ModeDir | 0755},
				nativesTestEntry{name: name[2], data: native}))
			second := c.library("test:second:1", []byte("second"))
			c.library("test:copy:1", []byte("first")) // same bytes, listed once
			client := c.client()

			got, err := PrepareClasspath(t.Context(), c.dir, client, platform, "amd64")
			if err != nil {
				t.Fatal(err)
			}
			if want := []string{first, second, client.ClientPath}; !slices.Equal(got.Entries, want) {
				t.Errorf("got entries %q, want %q", got.Entries, want)
			}
			if files, want := nativesTestFiles(t, got.NativesDir), []string{name[0], name[2]}; !slices.Equal(files, want) {
				t.Errorf("got natives %q, want %q", files, want)
			}
			data, err := os.ReadFile(filepath.Join(got.NativesDir, name[0]))
			if err != nil || !bytes.Equal(data, native) {
				t.Errorf("wrong native contents: %v", err)
			}
			again, err := PrepareClasspath(t.Context(), c.dir, client, platform, "amd64")
			if err != nil || again.NativesDir == got.NativesDir || filepath.Dir(again.NativesDir) != c.dir {
				t.Errorf("second call: %+v, %v", again, err)
			}
		})
	}
}

func TestPrepareClasspathModern(t *testing.T) {
	c := &nativesTestCache{t: t, dir: t.TempDir()}
	want := []string{
		c.library("org.lwjgl:lwjgl:3.3.3", []byte("java")),
		// Never opened as an archive, because LWJGL unpacks it.
		c.library("org.lwjgl:lwjgl:3.3.3:natives-linux", []byte("native")),
	}
	c.library("org.lwjgl:lwjgl:3.3.3:natives-windows", []byte("other"))
	client := c.client()
	got, err := PrepareClasspath(t.Context(), c.dir, client, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if want = append(want, client.ClientPath); !slices.Equal(got.Entries, want) {
		t.Errorf("got entries %q, want %q", got.Entries, want)
	}
	if files := nativesTestFiles(t, got.NativesDir); len(files) != 0 {
		t.Errorf("unexpected natives %q", files)
	}
}

func TestPrepareClasspathRejectsArchives(t *testing.T) {
	good := nativesTestLibrary("linux", "amd64")
	tests := []struct {
		name, want string
		entries    []nativesTestEntry
	}{
		{"traversal", "unsafe path", []nativesTestEntry{{name: "../evil.so", data: good}}},
		{"skipped traversal", "unsafe path", []nativesTestEntry{{name: "a.so", data: good}, {name: "META-INF/../../x", data: good}}},
		{"absolute", "unsafe path", []nativesTestEntry{{name: "/evil.so", data: good}}},
		{"backslash", "unsafe path", []nativesTestEntry{{name: `..\evil.so`, data: good}}},
		{"drive", "unsafe path", []nativesTestEntry{{name: "C:evil.so", data: good}}},
		{"device", "reserved on Windows", []nativesTestEntry{{name: "nul.so", data: good}}},
		{"link", "links and special files", []nativesTestEntry{{name: "a.so", data: []byte("/etc/passwd"), mode: fs.ModeSymlink | 0777}}},
		{"skipped link", "links and special files", []nativesTestEntry{{name: "a.so", data: good}, {name: "META-INF/x", data: []byte("/"), mode: fs.ModeSymlink | 0777}}},
		{"repeat", "already provided", []nativesTestEntry{{name: "a.so", data: good}, {name: "a.so", data: good}}},
		{"case collision", "already provided", []nativesTestEntry{{name: "a.so", data: good}, {name: "A.so", data: good}}},
		{"file as folder", "b.so", []nativesTestEntry{{name: "a.so", data: good}, {name: "a.so/b.so", data: good}}},
		{"Windows file", "library is for windows", []nativesTestEntry{{name: "a.dll", data: nativesTestLibrary("windows", "amd64")}}},
		{"macOS file", "library is for osx", []nativesTestEntry{{name: "a.so", data: good}, {name: "a.dylib", data: good}}},
		{"disguised", "not a Linux library", []nativesTestEntry{{name: "a.so", data: nativesTestLibrary("windows", "amd64")}}},
		{"truncated", "not a Linux library", []nativesTestEntry{{name: "a.so", data: good[:20]}}},
		{"wrong architecture", "no native libraries", []nativesTestEntry{{name: "a.so", data: nativesTestLibrary("linux", "arm64")}}},
		{"nothing native", "no native libraries", []nativesTestEntry{{name: "readme.txt", data: good}}},
		{"oversize", "file is too large", []nativesTestEntry{{name: "a.so", data: make([]byte, nativesMaxFile+1)}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := &nativesTestCache{t: t, dir: t.TempDir()}
			c.legacy("test:native:1", "linux", "", nativesTestJar(t, test.entries...))
			c.refuse(t.Context(), c.client(), "linux", test.want)
		})
	}

	t.Run("across jars", func(t *testing.T) {
		c := &nativesTestCache{t: t, dir: t.TempDir()}
		c.legacy("test:one:1", "linux", "", nativesTestJar(t, nativesTestEntry{name: "a.so", data: good}))
		c.legacy("test:two:1", "linux", "", nativesTestJar(t, nativesTestEntry{name: "A.so", data: good}))
		c.refuse(t.Context(), c.client(), "linux", "already provided by test:one:1")
	})
	t.Run("not an archive", func(t *testing.T) {
		c := &nativesTestCache{t: t, dir: t.TempDir()}
		c.legacy("test:native:1", "linux", "", []byte("plain"))
		c.refuse(t.Context(), c.client(), "linux", "not a valid zip")
	})
	t.Run("too many entries", func(t *testing.T) {
		c := &nativesTestCache{t: t, dir: t.TempDir()}
		var entries []nativesTestEntry
		for i := range nativesMaxEntries + 1 {
			entries = append(entries, nativesTestEntry{name: fmt.Sprint(i)})
		}
		c.legacy("test:native:1", "linux", "", nativesTestJar(t, entries...))
		c.refuse(t.Context(), c.client(), "linux", "too many archive entries")
	})
}

func TestNativesTotalLimit(t *testing.T) {
	out, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	good := nativesTestLibrary("linux", "amd64")
	x := nativesExtractor{out: out, platform: "linux", arch: "amd64", left: int64(len(good)), owners: map[string]string{}}
	raw := nativesTestJar(t, nativesTestEntry{name: "a.so", data: good}, nativesTestEntry{name: "b.so", data: good})
	if err := x.extract(t.Context(), LibraryFile{Name: "test"}, raw); err == nil || !strings.Contains(err.Error(), "exceed the size limit") {
		t.Errorf("got %v", err)
	}
}

func TestPrepareClasspathRechecksFiles(t *testing.T) {
	setup := func(t *testing.T) (c *nativesTestCache, library, native string, client PreparedClient) {
		c = &nativesTestCache{t: t, dir: t.TempDir()}
		library = c.library("test:first:1", []byte("first"))
		native = c.legacy("test:native:1", "linux", "", nativesTestJar(t,
			nativesTestEntry{name: "a.so", data: nativesTestLibrary("linux", "amd64")}))
		return c, library, native, c.client()
	}
	for i, kind := range []string{"library", "native", "client"} {
		t.Run(kind, func(t *testing.T) {
			c, library, native, client := setup(t)
			target := []string{library, native, client.ClientPath}[i]
			raw, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			raw[len(raw)-1] ^= 1
			if err := os.WriteFile(target, raw, 0600); err != nil {
				t.Fatal(err)
			}
			c.refuse(t.Context(), client, "linux", "published size or checksum")
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}
			c.refuse(t.Context(), client, "linux", "verify")
		})
	}
	t.Run("linked jar", func(t *testing.T) {
		c, library, _, client := setup(t)
		if err := os.Rename(library, library+".real"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Base(library)+".real", library); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		c.refuse(t.Context(), client, "linux", "regular launcher cache file")
	})
	t.Run("altered client", func(t *testing.T) {
		c, _, _, client := setup(t)
		changed := client
		changed.metadata = append(slices.Clone(client.metadata), ' ')
		c.refuse(t.Context(), changed, "linux", "does not match its checksum")
		changed = client
		changed.VersionID = "1.12.1"
		c.refuse(t.Context(), changed, "linux", "invalid Minecraft client")
		changed = client
		changed.ClientPath = filepath.Join(t.TempDir(), filepath.Base(client.ClientPath))
		c.refuse(t.Context(), changed, "linux", "different cache")
		c.refuse(t.Context(), PreparedClient{}, "linux", "version metadata")
	})
	t.Run("cancelled", func(t *testing.T) {
		c, _, _, client := setup(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		c.refuse(ctx, client, "linux", context.Canceled.Error())
	})
	t.Run("platform", func(t *testing.T) {
		c, _, _, client := setup(t)
		c.refuse(t.Context(), client, "darwin", "unsupported operating system")
	})
	t.Run("cache path", func(t *testing.T) {
		c, _, _, client := setup(t)
		if _, err := PrepareClasspath(t.Context(), "", client, "linux", "amd64"); err == nil {
			t.Error("accepted an empty cache path")
		}
		if _, err := PrepareClasspath(t.Context(), filepath.Join(c.dir, "a"+string(os.PathListSeparator)+"b"), client, "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "must not contain") {
			t.Errorf("got %v", err)
		}
	})
}
