package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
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
	for _, name := range []string{"Microsoft.Xna.Framework", "Microsoft.Xna.Framework.Game", "Microsoft.Xna.Framework.Graphics"} {
		if !vcMissing(filepath.Dir(exe), filepath.Join(filepath.Dir(system), "Microsoft.NET", "assembly", "GAC_32", name, "v4.0_4.0.0.0__842cf8be1de50553"), name+".dll") {
			continue
		}
		if !vcMissing(filepath.Dir(exe), filepath.Join(filepath.Dir(system), "Microsoft.NET", "assembly", "GAC_MSIL", name, "v4.0_4.0.0.0__842cf8be1de50553"), name+".dll") {
			continue
		}
		return errors.New("Terraria needs Microsoft XNA Framework 4.0 Refresh. Get xnafx40_redist.msi from Microsoft, run it, then start your server again.")
	}
	return nil
}
func checkTerrariaRuntime(dir, system string) error {
	if vcMissing(dir, system, "msvcr100.dll", "msvcp100.dll") {
		return errors.New("Terraria needs Microsoft Visual C++ 2010. Choose vcredist_x86.exe on Microsoft’s page, run it, then start your server again.")
	}
	if vcMissing(dir, system, "vcruntime140.dll", "msvcp140.dll") {
		return errors.New("Terraria needs Microsoft Visual C++ 2015 or later. Install the x86 version, then start your server again.")
	}
	return nil
}
func terrariaLocalRuntime(dir, apps string) {
	system, err := windows.GetSystemDirectory()
	if err != nil || apps == "" || !vcMissing(dir, filepath.Join(filepath.Dir(system), "SysWOW64"), "msvcr100.dll", "msvcp100.dll") {
		return
	}
	file := filepath.Join(apps, "common", "Steamworks Shared", "_CommonRedist", "vcredist", "2010", "vcredist_x86.exe")
	if st, e := os.Lstat(file); e != nil || !st.Mode().IsRegular() || st.Size() != 8990552 {
		return
	}
	data, e := os.ReadFile(file)
	if e != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != "67313b3d1bc86e83091e8de22981f14968f1a7fb12eb7ad467754c40cd94cc3d" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	extract := func(data []byte, member, want string) []byte {
		cmd := exec.CommandContext(ctx, filepath.Join(system, "tar.exe"), "-xOf", "-", member)
		// A regular handle is required for reliable LZX decompression on Windows.
		memberFile, err := os.CreateTemp(dir, ".checked-")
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
	cab := extract(data, "*.cab", "71c0acc75eecdf39051819dc7c26503583f6be6c43ab2c320853de15bece9978")
	if cab == nil {
		return
	}
	files := map[string][]byte{}
	for name, want := range terrariaCRT {
		data := extract(cab, "F_CENTRAL_"+strings.TrimSuffix(name, ".dll")+"_x86", want)
		if data == nil {
			return
		}
		files[name] = data
	}
	for name, data := range files {
		if os.WriteFile(filepath.Join(dir, name), data, 0600) != nil {
			return
		}
	}
}
