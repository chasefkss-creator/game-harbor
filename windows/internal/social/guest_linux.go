package social

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Only the reviewed Magic and rituals pack needs Forge's 1.20.1 processors.
// zlib-ng writes valid streams with different digests than Forge expects.
const guestForgePack = "ea44acff66e5d113c014ab02f0dcdb9154faf6e788ab3ee32b713b83eec5d6b8d007dd839d170c6880bce8c84bf4fd7291e986bcaf2359ea3ab579bac86fc1e8"
const guestZlibURL = "https://deb.debian.org/debian/pool/main/z/zlib/zlib1g_1.3.dfsg+really1.3.1-1+deb13u1_amd64.deb"
const guestZlibPackage = "8c27c342230503b73dfde629642c3b352e87b554e06d60cf58772f236a305ceb"
const guestZlibDigest = "6c13931760210e8b391b63a337dfe4071346c4ad6e3827694edb7b6989bb16dd"

func guestForgeProfile(dir, id string) bool {
	suffix, ok := strings.CutPrefix(id, "GameHarbor-"+guestForgePack[:16]+"-")
	if !ok || !packIDSuffix.MatchString(suffix) {
		return false
	}
	root, err := os.OpenRoot(filepath.Join(dir, id))
	if err != nil {
		return false
	}
	defer root.Close()
	return string(prismSmall(root, "harbor.sha512")) == guestForgePack
}

func guestForgeReady(base string) bool {
	root, err := os.OpenRoot(filepath.Join(base, "libraries", "net", "minecraft", "client", "1.20.1-20230612.114412"))
	if err != nil {
		return false
	}
	defer root.Close()
	for kind, sum := range map[string]string{
		"slim":  "b554e0780b332f4269b4f05586b19987a62cb3bd7917a8ef9c4c0bc92b642a8e",
		"extra": "f43d1ac034a8907edab190a17501fd4ca2b0af107d4231da364eeca8ab5ee317",
	} {
		name := "client-1.20.1-20230612.114412-" + kind + ".jar"
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 128<<20 {
			return false
		}
		f, err := root.Open(name)
		if err != nil {
			return false
		}
		h := sha256.New()
		_, err = io.Copy(h, io.LimitReader(f, 128<<20))
		f.Close()
		if err != nil || fmt.Sprintf("%x", h.Sum(nil)) != sum {
			return false
		}
	}
	return true
}

func guestDigest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func unpackGuestZlib(data []byte) ([]byte, error) {
	invalid := errors.New("Could not verify the Forge compression library.")
	if guestDigest(data) != guestZlibPackage {
		return nil, invalid
	}
	// Only the pinned Debian ar member, without executing package scripts.
	at := bytes.Index(data, []byte("data.tar.xz"))
	if at < 0 || at+60 >= len(data) {
		return nil, invalid
	}
	cmd := exec.Command("/usr/bin/xz", "-dc", "--single-stream")
	cmd.Env = []string{"PATH=/usr/bin"}
	cmd.Stdin = bytes.NewReader(data[at+60:])
	unpacked, err := cmd.Output()
	if err != nil {
		return nil, invalid
	}
	arc := tar.NewReader(bytes.NewReader(unpacked))
	for {
		header, err := arc.Next()
		if err != nil {
			return nil, invalid
		}
		if header.Name != "./usr/lib/x86_64-linux-gnu/libz.so.1.3.1" || header.Typeflag != tar.TypeReg {
			continue
		}
		library, err := io.ReadAll(io.LimitReader(arc, 1<<20))
		if err != nil || guestDigest(library) != guestZlibDigest {
			return nil, invalid
		}
		return library, nil
	}
}

func installGuestZlib(cache string, client *http.Client) (string, error) {
	invalid := errors.New("Could not verify the Forge library. Check your connection and xz installation, then retry Play in Prism.")
	if !filepath.IsAbs(cache) || strings.ContainsAny(cache, ":;\x00$") {
		return "", invalid
	}
	root, err := os.OpenRoot(cache)
	if err != nil {
		return "", invalid
	}
	defer root.Close()
	name := "game-harbor-zlib-" + guestZlibDigest[:16]
	if st, e := root.Lstat(name); e == nil {
		if !st.IsDir() || st.Mode().Perm() != 0500 {
			return "", invalid
		}
		folder, e := root.OpenRoot(name)
		if e != nil {
			return "", invalid
		}
		defer folder.Close()
		entries, e := os.ReadDir(filepath.Join(cache, name))
		if e != nil || len(entries) != 1 || guestDigest(prismSmall(folder, "libz.so.1")) != guestZlibDigest {
			return "", invalid
		}
		return filepath.Join(cache, name), nil
	}
	response, err := client.Get(guestZlibURL)
	if err != nil {
		return "", invalid
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", invalid
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 200000))
	if err != nil {
		return "", invalid
	}
	library, err := unpackGuestZlib(data)
	if err != nil {
		return "", invalid
	}
	stage, err := os.MkdirTemp(cache, ".guest-forge-")
	if err != nil {
		return "", invalid
	}
	defer os.RemoveAll(stage)
	if os.WriteFile(filepath.Join(stage, "libz.so.1"), library, 0400) != nil || os.Chmod(stage, 0500) != nil || root.Rename(filepath.Base(stage), name) != nil {
		os.Chmod(stage, 0700)
		return "", invalid
	}
	return filepath.Join(cache, name), nil
}

func prepareGuestLaunch(cmd *exec.Cmd, dir, id string) error {
	if runtime.GOARCH != "amd64" || !guestForgeProfile(dir, id) {
		return nil
	}
	needsCompat := false
	for _, path := range []string{"/usr/lib64/libz.so.1", "/usr/lib/libz.so.1"} {
		lib, err := filepath.EvalSymlinks(path)
		if err == nil && strings.Contains(filepath.Base(lib), "zlib-ng") {
			needsCompat = true
			break
		}
	}
	if !needsCompat {
		return nil
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, e := os.UserHomeDir()
		if e != nil {
			return e
		}
		base = filepath.Join(home, ".local", "share")
	}
	if guestForgeReady(filepath.Join(base, "PrismLauncher")) {
		return nil
	}
	// Prism forwards launches to an existing process without the new environment.
	// Leave that process, all profiles and global launcher preferences untouched.
	processes, _ := os.ReadDir("/proc")
	for _, p := range processes {
		if !p.IsDir() || p.Name()[0] < '0' || p.Name()[0] > '9' {
			continue
		}
		path, err := os.Readlink(filepath.Join("/proc", p.Name(), "exe"))
		if err == nil && path == cmd.Path {
			return errors.New("Quit Prism Launcher completely, including its tray icon, then choose Play in Prism again to finish Forge setup.")
		}
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(cache, 0700); err != nil {
		return err
	}
	folder, err := installGuestZlib(cache, &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
	if err != nil {
		return err
	}
	cmd.Env = append(cmd.Env, "LD_LIBRARY_PATH="+folder)
	return nil
}
