package minecraft

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Test the real pinned archives in temporary application folders. Only
// java -version executes. Never launch Minecraft or write an EULA here.
func TestManagedJavaLive(t *testing.T) {
	if os.Getenv("GH_JAVA_LIVE") != "1" {
		t.Skip("opt-in Windows Java downloads")
	}
	for _, v := range []string{"1.20.1", "1.21.4", "26.3"} {
		t.Run(v, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			home := t.TempDir()
			for _, key := range []string{"PATH", "APPDATA", "ProgramFiles", "JAVA_HOME"} {
				t.Setenv(key, home)
			}
			release, ok := FindRelease(v)
			if !ok {
				t.Fatal("release missing")
			}
			var phases []string
			phase := func(s string) { phases = append(phases, s) }
			java, e := serverJava(ctx, home, release, phase)
			if e != nil {
				t.Fatal(e)
			}
			if !strings.Contains(strings.Join(phases, " "), "Downloading Java") || !strings.HasPrefix(java, home+string(os.PathSeparator)) {
				t.Fatal("did not stage a private runtime", phases)
			}
			check := exec.CommandContext(ctx, java, "-version")
			isolateConsole(check)
			if !check.SysProcAttr.HideWindow || check.SysProcAttr.CreationFlags&0x08000000 == 0 {
				t.Fatal("visible Java console")
			}
			output, e := check.CombinedOutput()
			if e != nil || !strings.Contains(string(output), fmt.Sprintf("version \"%d.", release.Java)) {
				t.Fatal(e, string(output))
			}
			t.Log(strings.Split(string(output), "\n")[0])
			phases = nil
			same, e := serverJava(ctx, home, release, phase)
			if e != nil || same != java || strings.Contains(strings.Join(phases, " "), "Downloading Java") {
				t.Fatal("private cache was not reused", phases, e)
			}
			// A compatible user-configured runtime takes precedence.
			t.Setenv("JAVA_HOME", filepath.Dir(filepath.Dir(java)))
			phases = nil
			same, e = serverJava(ctx, t.TempDir(), release, phase)
			if e != nil || same != java || len(phases) != 0 {
				t.Fatal("ignored JAVA_HOME", phases, e)
			}
			t.Setenv("JAVA_HOME", home)
			// A modified ZIP must be replaced with independently verified
			// bytes. Exercise wrong sizes and a same-length edit.
			archive := filepath.Dir(filepath.Dir(java)) + ".zip"
			a := javaArchives[release.Java]
			switch release.Java {
			case 17:
				e = os.Truncate(archive, 127)
			case 21:
				e = os.Truncate(archive, a.size+1)
			case 25:
				f, err := os.OpenFile(archive, os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, e = f.WriteAt([]byte("bad"), 0)
				f.Close()
			}
			if e != nil {
				t.Fatal(e)
			}
			phases = nil
			same, e = serverJava(ctx, home, release, phase)
			if e != nil || same != java || !strings.Contains(strings.Join(phases, " "), "Downloading Java") {
				t.Fatal("corrupt archive not repaired", phases, e)
			}
			fixed, e := os.ReadFile(archive)
			if e != nil || int64(len(fixed)) != a.size || fmt.Sprintf("%x", sha256.Sum256(fixed)) != a.sha {
				t.Fatal("archive still damaged", e)
			}
			if staged, err := filepath.Glob(filepath.Join(home, ".java-*")); err != nil || len(staged) != 0 {
				t.Fatal("staging folder leaked", err, staged)
			}
			// Interrupt before the first file is written. The verified ZIP
			// should remain reusable, with no extracted or staging folder.
			if release.Java == 25 {
				interrupted := t.TempDir()
				if e := os.WriteFile(filepath.Join(interrupted, filepath.Base(archive)), fixed, 0600); e != nil {
					t.Fatal(e)
				}
				setup, stop := context.WithCancel(ctx)
				defer stop()
				if _, e = prepareJava(setup, interrupted, release.Java, func(text string) {
					if strings.HasPrefix(text, "Installing Java") {
						stop()
					}
				}); e != context.Canceled {
					t.Fatal("cancellation ignored", e)
				}
				entries, e := os.ReadDir(interrupted)
				if e != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(archive) {
					t.Fatal("partial installation leaked", entries, e)
				}
			}
			dll := filepath.Join(filepath.Dir(java), "java.dll")
			original, e := os.ReadFile(dll)
			if e != nil || len(original) == 0 {
				t.Fatal("Java DLL missing", e)
			}
			original[0] ^= 1
			if e = os.WriteFile(dll, original, 0700); e != nil {
				t.Fatal(e)
			}
			if _, e = serverJava(ctx, home, release, phase); e == nil || !strings.Contains(e.Error(), "folder changed") {
				t.Fatal("modified DLL not rejected", e)
			}
			original[0] ^= 1
			if e = os.WriteFile(dll, original, 0700); e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(filepath.Join(filepath.Dir(java), "unexpected.dll"), []byte("fixture"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = serverJava(ctx, home, release, phase); e == nil {
				t.Fatal("changed runtime accepted")
			}
		})
	}
}
