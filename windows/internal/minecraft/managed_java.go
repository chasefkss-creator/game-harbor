package minecraft

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"gameharbor/windows/internal/preflight"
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
	8:  {"https://github.com/adoptium/temurin8-binaries/releases/download/jdk8u514-b01/OpenJDK8U-jre_x64_windows_hotspot_8u514b01.zip", "24c1162da5716dc261a57544a9a97ab302f5b3bd425ebea68769a39a29af3efe", 40149424},
	17: {"https://github.com/adoptium/temurin17-binaries/releases/download/jdk-17.0.21.1%2B2/OpenJDK17U-jre_x64_windows_hotspot_17.0.21.1_2.zip", "739d8f2fd286dc2736d55cc8c9260980baefd275ad48cda242335bb0f08e0795", 43874958},
	21: {"https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jre_x64_windows_hotspot_21.0.13.1_2.zip", "e15ee1e54a5a3b38027a09cedfa87bc3348d7dd3ce50866dd3d9671d7fffc6c1", 49108427},
	25: {"https://github.com/adoptium/temurin25-binaries/releases/download/jdk-25.0.5.1%2B2/OpenJDK25U-jre_x64_windows_hotspot_25.0.5.1_2.zip", "3260a1b9899f30ac80d737daafc053042c525249f52d066101fbf81d78d73f25", 58599439},
}

// Resolve only the runtime for the built-in Minecraft release. The UI,
// downloaded packs and saved worlds cannot select an executable or URL.
// Run this on the host worker so a slow probe or download can be cancelled.
func serverJava(ctx context.Context, home string, release Release, phase func(string)) (string, error) {
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	var required []string
	if release.Version == "1.16.5" {
		// Prism's Java 8u51 reports the right major but rejects this installer flag.
		required = []string{legacyForgeProcessorLimit}
	}
	path, major := preflight.JavaVersion(probe, release.Java, required...)
	cancel()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if major == release.Java && filepath.IsAbs(path) {
		return path, nil
	}
	phase(fmt.Sprintf("Setting up Java %d for Minecraft %s. Keep this PC online for first setup…", release.Java, release.Version))
	return prepareJava(ctx, home, release.Java, phase)
}

// prepareJava returns the persistent per-user JVM shared by all worlds and
// trials. No caller owns a cleanup function. Only incomplete staging folders
// are temporary, and this function removes them before returning an error.
func prepareJava(ctx context.Context, home string, major int, phase func(string)) (string, error) {
	a, ok := javaArchives[major]
	bad := fmt.Errorf("Could not set up Java %d. Check your internet connection and free space, then start again.", major)
	if !ok || !filepath.IsAbs(home) {
		return "", bad
	}
	name := fmt.Sprintf("temurin-%d-%s.zip", major, a.sha[:12])
	valid := func(b []byte) bool { return int64(len(b)) == a.size && fmt.Sprintf("%x", sha256.Sum256(b)) == a.sha }
	var raw []byte
	path := filepath.Join(home, name)
	// Recover both truncated and oversized archives without reading an
	// unbounded file. Never follow or replace a link or unrelated directory.
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() {
			return "", bad
		}
		if st.Size() == a.size {
			f, e := os.Open(path)
			if e != nil {
				return "", bad
			}
			raw, e = io.ReadAll(io.LimitReader(f, a.size+1))
			f.Close()
			if e != nil {
				return "", bad
			}
		}
	} else if !os.IsNotExist(err) {
		return "", bad
	}
	if !valid(raw) {
		phase(fmt.Sprintf("Downloading Java %d for Game Harbor (%d MB). Keep this PC online…", major, (a.size+999999)/1000000))
		client := http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 4 || r.URL.Scheme != "https" || r.URL.User != nil || (r.URL.Host != "release-assets.githubusercontent.com" && r.URL.Host != "github.com" && r.URL.Host != "objects.githubusercontent.com") {
				return errors.New("Unexpected Java download location.")
			}
			return nil
		}}
		req, e := http.NewRequestWithContext(ctx, "GET", a.url, nil)
		if e != nil {
			return "", bad
		}
		resp, e := client.Do(req)
		if e != nil {
			return "", bad
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", bad
		}
		raw, e = io.ReadAll(io.LimitReader(resp.Body, a.size+1))
		if e != nil {
			return "", bad
		}
		if !valid(raw) {
			return "", fmt.Errorf("Java %d did not match the verified download. Check your connection and start again.", major)
		}
		if e = writeText(home, name, string(raw)); e != nil {
			return "", bad
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	phase(fmt.Sprintf("Verifying Java %d for Game Harbor…", major))
	z, e := zip.NewReader(bytes.NewReader(raw), a.size)
	if e != nil {
		return "", bad
	}
	// A stable per-version location lets Windows remember the user's network
	// choice. Recheck every byte, including DLLs, before reusing this path.
	target := filepath.Join(home, strings.TrimSuffix(name, ".zip"))
	executable := filepath.Join(target, "bin", "java.exe")
	if _, e := os.Lstat(target); !os.IsNotExist(e) {
		if !matchesJRE(target, z) || !regular(executable) {
			return "", fmt.Errorf("The Game Harbor Java %d folder changed. Move %s aside and start again.", major, filepath.Base(target))
		}
		return executable, nil
	}
	phase(fmt.Sprintf("Installing Java %d for Game Harbor only…", major))
	dir, e := os.MkdirTemp(home, ".java-")
	if e != nil {
		return "", bad
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(dir)
		}
	}()
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		_, rel, found := strings.Cut(f.Name, "/")
		if !found || !safePackPath(rel) || !filepath.IsLocal(rel) || !f.Mode().IsRegular() || f.UncompressedSize64 > 160<<20 {
			return "", bad
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		out := filepath.Join(dir, rel)
		b, e := readMember(f, 160<<20)
		if e != nil || os.MkdirAll(filepath.Dir(out), 0700) != nil || os.WriteFile(out, b, 0700) != nil {
			return "", bad
		}
	}
	java := filepath.Join(dir, "bin", "java.exe")
	if !regular(java) || !matchesJRE(dir, z) {
		return "", bad
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if e = os.Rename(dir, target); e != nil {
		return "", bad
	}
	published = true
	return executable, nil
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
