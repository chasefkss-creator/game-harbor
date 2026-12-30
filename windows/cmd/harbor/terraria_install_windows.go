package main

import (
	"archive/zip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const terrariaZIP = "https://terraria.org/api/download/pc-dedicated-server/terraria-server-1462.zip"
const terrariaSize = 57392259
const terrariaSHA = "51a1f96c9f2c781cfaa28bd2467d4d11427fad3da90c3e6d21984ba6278deb80"

var terrariaHashes = map[string]string{"GNS_Wrapper.dll": "7b8dedfec835b1a77168b0012eb4f17a8965e10ce8cef988e5944d973fb72c89", "OpenNAT.dll": "cde962c2ce8e04fcdb3b7b06a152d1b49444b04bc8c4f42e75e1f446bd89b744", "ReLogic.Native.dll": "0c132a8967c4cf437b3edbddb00f8e224b989ca8b90252fd965f73dca7f531a0", "steamnetworkingsockets.dll": "5b3210e57d18a3232f8275a34ba3e3b63eef3d2c6716ab58aaa025be4455ce8f", "TerrariaServer.exe": "f3da969a654e96c44dbc2dfce4c1409e903a0cdf2eae68b6ed5dba357a0e061c"}

type terrariaTask struct {
	Busy, Done bool
	Message    string
}

var terrariaGet struct {
	sync.Mutex
	state terrariaTask
}

func runTerrariaSetup(home string, start bool) terrariaTask {
	terrariaGet.Lock()
	defer terrariaGet.Unlock()
	if start && !terrariaGet.state.Busy {
		terrariaGet.state = terrariaTask{Busy: true, Message: "Preparing the Terraria server and checking Microsoft runtimes…"}
		go func() {
			exe, err := installTerraria(home)
			if err == nil {
				err = terrariaPrerequisites(exe)
			}
			terrariaGet.Lock()
			defer terrariaGet.Unlock()
			if err != nil {
				terrariaGet.state = terrariaTask{Message: err.Error()}
				return
			}
			terrariaGet.state = terrariaTask{Done: true, Message: "Terraria server 1.4.6.2 is ready. Use the same game version to join."}
		}()
	}
	return terrariaGet.state
}
func verifiedTerrariaDir(dir string) bool {
	meta, err := os.Lstat(dir)
	if err != nil || !meta.IsDir() || meta.Mode()&os.ModeSymlink != 0 {
		return false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	expected := map[string]string{}
	for k, v := range terrariaHashes {
		expected[k] = v
	}
	// A prior interrupted repair may have published only some pinned DLLs.
	for _, entry := range entries {
		n := entry.Name()
		if h := terrariaCRT[n]; h != "" {
			expected[n] = h
		}
		if h := terrariaXNA[n]; h != "" {
			expected[n] = h
		}
	}
	if len(entries) != len(expected) {
		return false
	}
	for name, want := range expected {
		st, err := root.Lstat(name)
		if err != nil || !st.Mode().IsRegular() || st.Size() > 30<<20 {
			return false
		}
		f, err := root.Open(name)
		if err != nil {
			return false
		}
		hash := sha256.New()
		_, err = io.Copy(hash, io.LimitReader(f, 30<<20))
		f.Close()
		if err != nil || fmt.Sprintf("%x", hash.Sum(nil)) != want {
			return false
		}
	}
	return true
}
func installedTerraria(home string) string {
	dir := filepath.Join(home, "TerrariaServer-1462")
	if !verifiedTerrariaDir(dir) {
		return ""
	}
	return filepath.Join(dir, "TerrariaServer.exe")
}
func installTerraria(home string) (string, error) {
	if path := installedTerraria(home); path != "" {
		terrariaLocalRuntime(filepath.Dir(path), steamApps())
		if installedTerraria(home) == "" {
			return "", errors.New("Terraria files changed during setup. Check the installation.")
		}
		return path, nil
	}
	dir := filepath.Join(home, "TerrariaServer-1462")
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		return "", errors.New("Game Harbor’s Terraria server files changed. Move the TerrariaServer-1462 folder aside, then try again. Your worlds are stored separately.")
	}
	client := &http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("GET", terrariaZIP, nil)
	req.Header.Set("User-Agent", "GameHarbor/1.0 (+https://github.com/chasefkss-creator/game-harbor)")
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("Could not reach Terraria.org. Check your internet connection and retry.")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", errors.New("This server download is unavailable. Install Terraria in Steam and refresh.")
	}
	return unpackTerraria(home, res.Body)
}
func unpackTerraria(home string, body io.Reader) (string, error) {
	fail := errors.New("The Terraria download did not pass verification. Retry or verify Terraria in Steam.")
	tmp, err := os.MkdirTemp(home, ".terraria-install-")
	if err != nil {
		return "", errors.New("Cannot save the Terraria server. Check free space and try again.")
	}
	defer os.RemoveAll(tmp)
	archive := filepath.Join(tmp, "server.zip")
	f, err := os.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(body, terrariaSize+1))
	if err != nil || size != terrariaSize || fmt.Sprintf("%x", hash.Sum(nil)) != terrariaSHA {
		return "", fail
	}
	zipfile, err := zip.NewReader(f, size)
	if err != nil {
		return "", fail
	}
	dir := filepath.Join(tmp, "verified")
	if err = os.Mkdir(dir, 0700); err != nil {
		return "", err
	}
	for _, z := range zipfile.File {
		name, ok := strings.CutPrefix(z.Name, "1462/Windows/")
		if !ok || terrariaHashes[name] == "" {
			continue
		}
		if !z.Mode().IsRegular() || z.UncompressedSize64 > 30<<20 {
			return "", fail
		}
		src, err := z.Open()
		if err != nil {
			return "", fail
		}
		dst, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
		if err != nil {
			src.Close()
			return "", err
		}
		_, err = io.Copy(dst, io.LimitReader(src, 30<<20))
		src.Close()
		if e := dst.Close(); err != nil || e != nil {
			return "", fail
		}
	}
	terrariaLocalRuntime(dir, steamApps())
	if !verifiedTerrariaDir(dir) {
		return "", fail
	}
	if err = os.Rename(dir, filepath.Join(home, "TerrariaServer-1462")); err != nil {
		return "", err
	}
	return filepath.Join(home, "TerrariaServer-1462", "TerrariaServer.exe"), nil
}
