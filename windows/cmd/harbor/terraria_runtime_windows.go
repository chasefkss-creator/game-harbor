package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// The Terraria 1.4.6.2 Windows engine loads the x86 2010 CRT. When Steam
// already has this specific signed Microsoft package, reuse its two runtime
// files only in our private engine. Never install anything system-wide or
// write to the Steam library. No Microsoft binaries are shipped by Harbor.
var terrariaCRT = map[string]string{
	"msvcp100.dll": "d769fafa2b3232de9fa7153212ba287f68e745257f1c00fafb511e7a02de7adf",
	"msvcr100.dll": "60c06e0fa4449314da3a0a87c1a9d9577df99226f943637e06f61188e5862efa",
}

func vcMissing(dir, system string, libs ...string) bool {
	for _, name := range libs {
		if st, e := os.Stat(filepath.Join(system, name)); e == nil && st.Mode().IsRegular() {
			continue
		}
		if st, e := os.Stat(filepath.Join(dir, name)); e == nil && st.Mode().IsRegular() {
			continue
		}
		return true
	}
	return false
}
func terrariaPrerequisites(exe string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return errors.New("Windows could not check the Terraria runtime. Try again.")
	}
	if err := checkTerrariaRuntime(filepath.Dir(exe), filepath.Join(filepath.Dir(system), "SysWOW64")); err != nil {
		return err
	}
	if missingXNA(filepath.Dir(exe), system) {
		return errors.New("Terraria needs Microsoft XNA Framework 4.0 Refresh. Choose Repair server files or install xnafx40_redist.msi from Microsoft.")
	}
	return nil
}
func missingXNA(dir, system string) bool {
	for dll := range terrariaXNA {
		name := strings.TrimSuffix(dll, ".dll")
		if !vcMissing(dir, filepath.Join(filepath.Dir(system), "Microsoft.NET", "assembly", "GAC_32", name, "v4.0_4.0.0.0__842cf8be1de50553"), name+".dll") {
			continue
		}
		if !vcMissing(dir, filepath.Join(filepath.Dir(system), "Microsoft.NET", "assembly", "GAC_MSIL", name, "v4.0_4.0.0.0__842cf8be1de50553"), name+".dll") {
			continue
		}
		return true
	}
	return false
}
func checkTerrariaRuntime(dir, system string) error {
	if vcMissing(dir, system, "msvcr100.dll", "msvcp100.dll") {
		return errors.New("Terraria needs Microsoft Visual C++ 2010. Choose Repair server files or install vcredist_x86.exe from Microsoft.")
	}
	if vcMissing(dir, system, "vcruntime140.dll", "msvcp140.dll") {
		return errors.New("Terraria needs Microsoft Visual C++ 2015 or later. Install the x86 version, then start your server again.")
	}
	return nil
}

// Only these Microsoft packages and these exact extracted files are accepted.
// The setup button prepares private copies. No installer is executed.
var terrariaXNA = map[string]string{
	"Microsoft.Xna.Framework.dll":          "38e7093f52d7474bbc6256906519781a1210d7da50a1c667b52716fcf49ca130",
	"Microsoft.Xna.Framework.Game.dll":     "b5dffdd8125abef2a4507ba4e1d2f11062143f0a63d48fe4f298b95ad746a1f0",
	"Microsoft.Xna.Framework.Graphics.dll": "560080fc39021c611ca9d076dcebed312faf6d7d1413c2dc523683ea635e9f55",
	"Microsoft.Xna.Framework.Xact.dll":     "a14d5364dca7cf49fb90639e87ba04d52b59a700dc9198efa5707ce8eae28f0a",
}

func runtimeHash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func microsoftPackage(url string, size int64, hash string) []byte {
	client := http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(url)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, size+1))
	if err != nil || int64(len(b)) != size || runtimeHash(b) != hash {
		return nil
	}
	return b
}

// The pinned MSI stores product.cab in a chain of 512-byte compound-file
// sectors, beginning at sector 9. Read only that stream and verify it before tar.
func xnaCab(msi []byte) []byte {
	if len(msi) != 7059456 || runtimeHash(msi) != "2b03c130c4bb5f106b9619bea8150201f7e982709cfe9a0cc8bde75ff0a83b27" {
		return nil
	}
	const size = 6254384
	cab := make([]byte, 0, size)
	sector := 9
	for len(cab) < size {
		if sector >= len(msi)/512-1 {
			return nil
		}
		off := 512 + sector*512
		cab = append(cab, msi[off:off+min(512, size-len(cab))]...)
		fat := int(binary.LittleEndian.Uint32(msi[76+4*(sector/128):]))
		if fat >= len(msi)/512-1 {
			return nil
		}
		sector = int(binary.LittleEndian.Uint32(msi[512+fat*512+4*(sector%128):]))
	}
	if runtimeHash(cab) != "1a328ab5226e2bdfc8b7b71779b1d1d45a4fb0e908d11fd0c4ea1d28badf015b" {
		return nil
	}
	return cab
}

func terrariaRedist(apps string) []byte {
	if apps != "" {
		file := filepath.Join(apps, "common", "Steamworks Shared", "_CommonRedist", "vcredist", "2010", "vcredist_x86.exe")
		if st, e := os.Lstat(file); e == nil && st.Mode().IsRegular() && st.Size() == 8990552 {
			if b, e := os.ReadFile(file); e == nil && runtimeHash(b) == "67313b3d1bc86e83091e8de22981f14968f1a7fb12eb7ad467754c40cd94cc3d" {
				return b
			}
		}
	}
	return microsoftPackage("https://download.microsoft.com/download/1/6/5/165255e7-1014-4d0a-b094-b6a430a6bffc/vcredist_x86.exe", 8993744, "99dce3c841cc6028560830f7866c9ce2928c98cf3256892ef8e6cf755147b0d8")
}

func terrariaLocalRuntime(dir, apps string) {
	system, err := windows.GetSystemDirectory()
	if err != nil || !verifiedTerrariaDir(dir) {
		return
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".dependencies-")
	if err != nil {
		return
	}
	defer os.RemoveAll(tmp)
	extract := func(data []byte, member, want string) []byte {
		if len(data) == 0 {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(system, "tar.exe"), "-xOf", "-", member)
		// A regular handle is required for reliable LZX decompression on Windows.
		memberFile, err := os.CreateTemp(tmp, ".checked-")
		if err != nil {
			return nil
		}
		defer os.Remove(memberFile.Name())
		defer memberFile.Close()
		if _, err = memberFile.Write(data); err != nil {
			return nil
		}
		if _, err = memberFile.Seek(0, 0); err != nil {
			return nil
		}
		cmd.Stdin = memberFile
		cmd.Dir = system
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		out, e := cmd.Output()
		if e != nil || fmt.Sprintf("%x", sha256.Sum256(out)) != want {
			return nil
		}
		return out
	}

	// Publish only complete verified files, never replace existing dependencies.
	add := func(name string, b []byte) {
		if b == nil {
			return
		}
		src := filepath.Join(tmp, name)
		if os.WriteFile(src, b, 0600) != nil {
			return
		}
		from, e := windows.UTF16PtrFromString(src)
		if e != nil {
			return
		}
		to, e := windows.UTF16PtrFromString(filepath.Join(dir, name))
		if e != nil {
			return
		}
		// MoveFile fails if a file already exists. Preflight checks the result.
		_ = windows.MoveFile(from, to)
	}
	if vcMissing(dir, filepath.Join(filepath.Dir(system), "SysWOW64"), "msvcr100.dll", "msvcp100.dll") {
		cab := extract(terrariaRedist(apps), "*.cab", "71c0acc75eecdf39051819dc7c26503583f6be6c43ab2c320853de15bece9978")
		for name, want := range terrariaCRT {
			add(name, extract(cab, "F_CENTRAL_"+strings.TrimSuffix(name, ".dll")+"_x86", want))
		}
	}
	if missingXNA(dir, system) {
		cab := xnaCab(microsoftPackage("https://download.microsoft.com/download/5/3/a/53a804c8-ec78-43cd-a0f0-2fb4d45603d3/xnafx40_redist.msi", 7059456, "2b03c130c4bb5f106b9619bea8150201f7e982709cfe9a0cc8bde75ff0a83b27"))
		for name, want := range terrariaXNA {
			add(name, extract(cab, strings.ReplaceAll(name, ".", "_")+"_GAC", want))
		}
	}
}
