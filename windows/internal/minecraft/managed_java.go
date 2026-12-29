package minecraft

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Windows x64 Temurin archives. Only obtain a JVM for the chosen world if
// there is no compatible local installation. Never change PATH or Java defaults.
var javaArchives = map[int]struct {
	url, sha string
	size     int64
}{
	17: {"https://github.com/adoptium/temurin17-binaries/releases/download/jdk-17.0.21.1%2B2/OpenJDK17U-jre_x64_windows_hotspot_17.0.21.1_2.zip", "739d8f2fd286dc2736d55cc8c9260980baefd275ad48cda242335bb0f08e0795", 43874958},
	21: {"https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jre_x64_windows_hotspot_21.0.13.1_2.zip", "e15ee1e54a5a3b38027a09cedfa87bc3348d7dd3ce50866dd3d9671d7fffc6c1", 49108427},
}

func managedJava(ctx context.Context, home string, major int) (string, func(), error) {
	a, ok := javaArchives[major]
	bad := fmt.Errorf("Could not prepare Java %d. Check your connection and disk space or install Temurin Java %d.", major, major)
	if !ok {
		return "", nil, bad
	}
	name := fmt.Sprintf("temurin-%d-%s.zip", major, a.sha[:12])
	valid := func(b []byte) bool { return int64(len(b)) == a.size && fmt.Sprintf("%x", sha256.Sum256(b)) == a.sha }
	var raw []byte
	path := filepath.Join(home, name)
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() || st.Size() > a.size {
			return "", nil, bad
		}
		raw, _ = os.ReadFile(path)
	}
	if !valid(raw) {
		client := http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 4 || r.URL.Scheme != "https" || r.URL.User != nil || (r.URL.Host != "release-assets.githubusercontent.com" && r.URL.Host != "github.com" && r.URL.Host != "objects.githubusercontent.com") {
				return errors.New("Unexpected Java download location.")
			}
			return nil
		}}
		req, e := http.NewRequestWithContext(ctx, "GET", a.url, nil)
		if e != nil {
			return "", nil, bad
		}
		resp, e := client.Do(req)
		if e != nil {
			return "", nil, bad
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", nil, bad
		}
		raw, e = io.ReadAll(io.LimitReader(resp.Body, a.size+1))
		if e != nil || !valid(raw) {
			return "", nil, bad
		}
		if e = writeText(home, name, string(raw)); e != nil {
			return "", nil, bad
		}
	}
	z, e := zip.NewReader(bytes.NewReader(raw), a.size)
	if e != nil {
		return "", nil, bad
	}
	// A stable per-version location lets Windows remember the user's network
	// choice. Recheck every byte, including DLLs, before reusing this path.
	target := filepath.Join(home, strings.TrimSuffix(name, ".zip"))
	executable := filepath.Join(target, "bin", "java.exe")
	if _, e := os.Lstat(target); !os.IsNotExist(e) {
		if !matchesJRE(target, z) || !regular(executable) {
			return "", nil, fmt.Errorf("The Game Harbor Java %d folder changed. Move %s aside and start again.", major, filepath.Base(target))
		}
		return executable, func() {}, nil
	}
	dir, e := os.MkdirTemp(home, ".java-")
	if e != nil {
		return "", nil, bad
	}
	clean := func() { _ = os.RemoveAll(dir) }
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		_, rel, found := strings.Cut(f.Name, "/")
		if !found || !safePackPath(rel) || !filepath.IsLocal(rel) || !f.Mode().IsRegular() || f.UncompressedSize64 > 160<<20 {
			clean()
			return "", nil, bad
		}
		if ctx.Err() != nil {
			clean()
			return "", nil, ctx.Err()
		}
		out := filepath.Join(dir, rel)
		b, e := readMember(f, 160<<20)
		if e != nil || os.MkdirAll(filepath.Dir(out), 0700) != nil || os.WriteFile(out, b, 0700) != nil {
			clean()
			return "", nil, bad
		}
	}
	java := filepath.Join(dir, "bin", "java.exe")
	if !regular(java) {
		clean()
		return "", nil, bad
	}
	if e = os.Rename(dir, target); e != nil {
		clean()
		return "", nil, bad
	}
	return executable, func() {}, nil
}

func matchesJRE(dir string, z *zip.Reader) bool {
	expected := map[string]*zip.File{}
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		_, name, found := strings.Cut(f.Name, "/")
		if !found || !safePackPath(name) || !filepath.IsLocal(name) || expected[name] != nil {
			return false
		}
		expected[name] = f
	}
	st, e := os.Lstat(dir)
	if e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return false
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return false
	}
	defer root.Close()
	mismatch := errors.New("Java verification failed.")
	e = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, e error) error {
		if e != nil || d.Type()&os.ModeSymlink != 0 {
			return mismatch
		}
		if d.IsDir() {
			return nil
		}
		zf := expected[name]
		st, e := d.Info()
		if e != nil || !st.Mode().IsRegular() || zf == nil || uint64(st.Size()) != zf.UncompressedSize64 {
			return mismatch
		}
		ref, e := readMember(zf, 160<<20)
		if e != nil {
			return mismatch
		}
		f, e := root.Open(name)
		if e != nil {
			return mismatch
		}
		defer f.Close()
		data, e := io.ReadAll(io.LimitReader(f, st.Size()+1))
		if e != nil || !bytes.Equal(ref, data) {
			return mismatch
		}
		delete(expected, name)
		return nil
	})
	return e == nil && len(expected) == 0
}
