package social

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gameharbor.local/pack-helper/packcheck"
)

func TestInstallClientPackLive(t *testing.T) {
	if os.Getenv("GH_PACK_INSTALL_LIVE") != "1" {
		t.Skip("set GH_PACK_INSTALL_LIVE=1 to fetch public packs and payloads")
	}
	for _, v := range []struct {
		project, release, game, prefix string
		count                          int
	}{
		{"DrK7FwQ7", "rQYtNAVI", "1.20.1", "ea44acff66e5d113c014ab02f0dcdb9154fa", 80},
		{"lO7bEBIc", "Mp1gCapq", "1.21.1", "995cb4ed266b2be8a399464a9997bc084acf", 23},
		{"BYN9yKrV", "piNn0bLC", "26.4.1", "5922e3d9278c5045360573a7cbc7931d8e48", 26},
		{"1KVo5zza", "TB8JallB", "26.3", "d239f59b18c2a5957dd09a0988dc9aba5326", 50},
		{"kUSmramu", "6aL9CY00", "26.4.1", "bd26a4cfbf352346c991b6b624e41e488924", 170},
	} {
		t.Run(v.release, func(t *testing.T) {
			client := &http.Client{Timeout: 2 * time.Minute}
			digest, e := hex.DecodeString(v.prefix)
			if e != nil {
				t.Fatal(e)
			}
			p, e := packcheck.Review(client, v.project, v.release, v.game, digest)
			if e != nil {
				t.Fatal(e)
			}
			dir := t.TempDir()
			var done int
			id, e := installClientPack(t.Context(), client, dir, v.game, p, func(n, m int) { done = n })
			if e != nil {
				t.Fatal(e)
			}
			if done != v.count {
				t.Fatal("incorrect file count", done)
			}
			if v.release == "rQYtNAVI" || v.release == "Mp1gCapq" {
				if b, e := os.ReadFile(filepath.Join(dir, id, "minecraft", "options.txt")); e != nil || string(b) != "onboardAccessibility:false\n" {
					t.Fatal("fresh invitation stalled at accessibility introduction", e)
				}
				uid, version, count := "net.neoforged", "21.1.90", 22
				if v.release == "rQYtNAVI" {
					b, e := os.ReadFile(filepath.Join(dir, id, "minecraft", "config", "fml.toml"))
					if e != nil || runtime.GOOS == "linux" && !bytes.Contains(b, []byte("earlyWindowControl = false")) {
						t.Fatal("Forge splash workaround", e)
					}
					uid, version, count = "net.minecraftforge", "47.2.17", 92
					if !strings.Contains(p.Omissions, "Fabric-only") || !strings.Contains(p.Omissions, "CTOV") || !strings.Contains(p.Omissions, "tutorial.html") {
						t.Fatal("missing warning")
					}
				}
				raw, err := os.ReadFile(filepath.Join(dir, id, "mmc-pack.json"))
				if err != nil {
					t.Fatal(err)
				}
				var mmc struct {
					Components []struct{ UID, Version string }
				}
				if json.Unmarshal(raw, &mmc) != nil || len(mmc.Components) != 2 || mmc.Components[0].UID != "net.minecraft" || mmc.Components[0].Version != v.game || mmc.Components[1].UID != uid || mmc.Components[1].Version != version {
					t.Fatal("bad Prism components", string(raw))
				}
				n := 0
				err = filepath.WalkDir(filepath.Join(dir, id, "minecraft", "config"), func(path string, d os.DirEntry, e error) error {
					if e != nil {
						return e
					}
					if !d.IsDir() {
						n++
					}
					return nil
				})
				if err != nil || n != count {
					t.Fatal("incorrect config count", n, err)
				}
				for _, entry := range p.Files {
					if strings.Contains(entry.Path, "friendsandfoes") || strings.Contains(entry.Path, "friends-and-foes") {
						t.Fatal("incompatible mod in Forge pack")
					}
				}
			}
			again, e := installClientPack(context.Background(), client, dir, v.game, p, nil)
			if e != nil || id != again {
				t.Fatal("verified profile not reused", again, e)
			}
			t.Log("verified and reused", p.Title, p.Version, p.Loader, p.LoaderVersion, done, "files", p.Omissions)
		})
	}
}

type packTestSource func(*http.Request) *http.Response

func (fn packTestSource) RoundTrip(q *http.Request) (*http.Response, error) { return fn(q), nil }

func installFixture(t *testing.T, extra string) *packcheck.ReviewInfo {
	t.Helper()
	p := &packcheck.ReviewInfo{Title: "My Pack\nPreLaunchCommand=bad", Version: "2.0", Fabric: "0.20.1", Loader: "fabric", LoaderVersion: "0.20.1", Digest: strings.Repeat("a", 128)}
	for _, n := range []string{"demo.jar", "quiet.jar.disabled", "extra.jar"} {
		item := packcheck.Entry{Size: 4, Path: "mods/" + n, Downloads: []string{"https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/" + strings.TrimSuffix(n, ".disabled")}}
		item.Hashes.SHA1 = fmt.Sprintf("%x", sha1.Sum([]byte("demo")))
		item.Hashes.SHA512 = fmt.Sprintf("%x", sha512.Sum512([]byte("demo")))
		if extra == "sha1" {
			item.Hashes.SHA1 = strings.Repeat("0", 40)
		}
		if extra == "sha512" {
			item.Hashes.SHA512 = strings.Repeat("0", 128)
		}
		if n == "extra.jar" {
			item.Env = map[string]string{"client": "optional"}
		}
		p.Files = append(p.Files, item)
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	write := func(name string, data any) {
		f, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.NewEncoder(f).Encode(data); e != nil {
			t.Fatal(e)
		}
	}
	write("modrinth.index.json", map[string]any{"game": "minecraft", "formatVersion": 1, "dependencies": map[string]string{"minecraft": "26.3", "fabric-loader": p.Fabric}, "files": p.Files})
	write("client-overrides/config/demo.json", map[string]any{"allow": true})
	if strings.Contains(extra, "/") {
		write(extra, 1)
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	p.Data = b.Bytes()
	return p
}

func TestInstallAndRepair(t *testing.T) {
	root := t.TempDir()
	p := installFixture(t, "")
	var calls atomic.Int32
	client := &http.Client{Transport: packTestSource(func(r *http.Request) *http.Response {
		calls.Add(1)
		return &http.Response{StatusCode: 200, ContentLength: 4, Body: io.NopCloser(strings.NewReader("demo"))}
	})}
	install := func() string {
		t.Helper()
		last := -1
		id, e := installClientPack(t.Context(), client, root, "26.3", p, func(n, m int) {
			if n < last || n > m || m != 2 {
				t.Error("bad progress", n, m)
			}
			last = n
		})
		if e != nil || last != 2 {
			t.Fatal(e, last)
		}
		return id
	}
	id := install()
	location := func(name string) string { return filepath.Join(root, id, name) }
	get := func(name string) string {
		t.Helper()
		b, e := os.ReadFile(location(name))
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	put := func(name, body string) {
		t.Helper()
		if e := os.MkdirAll(filepath.Dir(location(name)), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(location(name), []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if calls.Load() != 2 || get("minecraft/mods/quiet.jar.disabled") != "demo" || !strings.Contains(get("minecraft/config/demo.json"), "allow") {
		t.Fatal("payloads")
	}
	if _, e := os.Stat(location("minecraft/mods/extra.jar")); !os.IsNotExist(e) {
		t.Fatal("optional mod installed")
	}
	cfg := get("instance.cfg")
	if strings.Contains(cfg, "\nPreLaunchCommand=bad") || !strings.Contains(cfg, "Game Harbor - My Pack") {
		t.Fatal(cfg)
	}
	if previousProfile(root, p.Digest) != id {
		t.Fatal("previous profile not offered")
	}
	put("instance.cfg", cfg+"lastLaunchTime=123\nOverrideMemory=true\nMinMemAlloc=512\nMaxMemAlloc=4096\n")
	put("minecraft/crash-reports/crash-test.txt", "test")
	put("minecraft/resourcepacks/local.zip", "textures")
	put("minecraft/logs/latest.log", "test")
	put("minecraft/servers.dat", "state")
	put("minecraft/usercache.json", "[]")
	put("minecraft/config/demo.json", "{}")
	put("minecraft/config/sodium-options.json", "{}")
	put("minecraft/options.txt", "foo:true")
	if install() != id || calls.Load() != 2 {
		t.Fatal("did not reuse on normal activity")
	}
	put("instance.cfg", cfg+"JvmArgs=-javaagent:malicious.jar\n")
	newID := install()
	if newID == id || calls.Load() != 2 || !strings.Contains(get("instance.cfg"), "javaagent") {
		t.Fatal("unsafe hook reused, or old user data overwritten")
	}
	id = newID
	put("minecraft/mods/extra.jar", "bad!")
	newID = install()
	if newID == id || calls.Load() != 2 || get("minecraft/mods/extra.jar") != "bad!" {
		t.Fatal("unapproved mod or unnecessary download")
	}
	id = newID
	put("minecraft/mods/demo.jar", "evil")
	// Older known-good local copies may still satisfy this download.
	newID = install()
	if newID == id || get("minecraft/mods/demo.jar") != "evil" {
		t.Fatal("modified instance reused")
	}
	id = newID
	if get("minecraft/mods/demo.jar") != "demo" {
		t.Fatal("corrupt reuse")
	}
}

func TestInstallRejectsAndCleans(t *testing.T) {
	for _, kind := range []string{"short", "long", "redirect", "cancel", "sha1", "sha512", "client-overrides/../escape.txt", "overrides/config/scripts/run.txt", "overrides/config/../../instance.cfg", "overrides/mods/evil.jar", "overrides/config/script.bat"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			extra := ""
			if strings.Contains(kind, "/") {
				extra = kind
			}
			p := installFixture(t, kind)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			client := &http.Client{Transport: packTestSource(func(r *http.Request) *http.Response {
				if extra != "" || r.URL.Host != "cdn.modrinth.com" {
					t.Error("unexpected network access", r.URL)
				}
				data := "demo"
				switch kind {
				case "short":
					data = "dem"
				case "long":
					data = "demoo"
				case "redirect":
					return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://example.invalid/x"}}, Body: http.NoBody}
				}
				return &http.Response{StatusCode: 200, ContentLength: -1, Body: io.NopCloser(strings.NewReader(data))}
			})}
			id, e := installClientPack(ctx, client, dir, "26.3", p, func(n, m int) {
				if kind == "cancel" && n == 1 {
					cancel()
				}
			})
			if e == nil || id != "" {
				t.Fatal("unsafe install", id)
			}
			if kind == "cancel" && !errors.Is(e, context.Canceled) {
				t.Fatal(e)
			}
			if names, err := os.ReadDir(dir); err != nil || len(names) != 0 {
				t.Fatal("staging left behind", names, err)
			}
		})
	}
}

func TestInstallIgnoresLinkedProfileFiles(t *testing.T) {
	root := t.TempDir()
	p := installFixture(t, "")
	var calls atomic.Int32
	client := &http.Client{Transport: packTestSource(func(r *http.Request) *http.Response {
		calls.Add(1)
		return &http.Response{StatusCode: 200, ContentLength: 4, Body: io.NopCloser(strings.NewReader("demo"))}
	})}
	first, e := installClientPack(t.Context(), client, root, "26.3", p, nil)
	if e != nil {
		t.Fatal(e)
	}
	linked := filepath.Join(root, first, "minecraft", "mods", "demo.jar")
	personal := filepath.Join(t.TempDir(), "personal.jar")
	if e = os.Rename(linked, personal); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(personal, linked); e != nil {
		t.Skip("symlink not available:", e)
	}
	second, e := installClientPack(t.Context(), client, root, "26.3", p, nil)
	if e != nil || first == second || calls.Load() != 3 {
		t.Fatal("expected one fresh download for the symlink", e, calls.Load())
	}
	if data, e := os.ReadFile(personal); e != nil || string(data) != "demo" {
		t.Fatal("changed personal file", e)
	}
}

// Read-only regression for a closed, already-played Adrenaline QA profile.
// Never call installClientPack on a user directory.
func TestPlayedAdrenalineReadOnly(t *testing.T) {
	name := os.Getenv("GH_PLAYED_ADRENALINE_FIXTURE")
	if name == "" {
		t.Skip("provide a closed test profile")
	}
	digest, _ := hex.DecodeString("5922e3d9278c5045360573a7cbc7931d8e48")
	info, e := packcheck.Review(&http.Client{Timeout: 30 * time.Second}, "BYN9yKrV", "piNn0bLC", "26.4.1", digest)
	if e != nil {
		t.Fatal(e)
	}
	plan, e := planClientPack("26.4.1", info)
	if e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(name)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	for _, n := range []string{"instance.cfg", "mmc-pack.json"} {
		b, err := root.ReadFile(n)
		if err != nil || !samePackMetadata(n, b, plan[n].data) {
			t.Fatal("unrecognized Prism fields in", n, err)
		}
	}
	if !reusablePack(t.Context(), root, plan) {
		t.Fatal("played profile failed reuse check")
	}
}

func TestRetryOnePayload(t *testing.T) {
	p := installFixture(t, "")
	var attempts, other atomic.Int32
	client := &http.Client{Transport: packTestSource(func(q *http.Request) *http.Response {
		code, data := 200, "demo"
		if strings.HasSuffix(q.URL.Path, "demo.jar") {
			switch attempts.Add(1) {
			case 1:
				data = "bad"
			case 2:
				code = 503
			}
		} else {
			other.Add(1)
		}
		return &http.Response{StatusCode: code, ContentLength: -1, Body: io.NopCloser(strings.NewReader(data))}
	})}
	root := t.TempDir()
	id, err := installClientPack(t.Context(), client, root, "26.3", p, nil)
	if err != nil || attempts.Load() != 3 || other.Load() != 1 {
		t.Fatal("incorrect per-file retry", err, attempts.Load(), other.Load())
	}
	b, e := os.ReadFile(filepath.Join(root, id, "minecraft", "mods", "demo.jar"))
	if e != nil || string(b) != "demo" {
		t.Fatal("mixed old and new data", e)
	}
}

func TestPlayedProfileChecks(t *testing.T) {
	plan, err := planClientPack("26.3", installFixture(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	want := plan["instance.cfg"].data
	cfg := string(want) + "AutomaticJava=true\nEnv={}\nPreLoadCommand=\nJvmArgs=\nOverrideEnv=false\nOverrideJavaArgs=false\n"
	if !samePackMetadata("instance.cfg", []byte(cfg), want) {
		t.Fatal("Prism defaults")
	}
	for _, unsafe := range []string{"OverrideMemory=true\nMinMemAlloc=4096\nMaxMemAlloc=1024", "OverrideMemory=true\nMinMemAlloc=512\nMaxMemAlloc=9999999", "OverrideJavaArgs=true", "PreLoadCommand=go", "JavaPath=/tmp/java", "WrapperCommand=test", "Env={X=Y}", "GlobalDataPacksPath=/test", "JvmArgs=-javaagent:test.jar"} {
		if samePackMetadata("instance.cfg", []byte(cfg+unsafe+"\n"), want) {
			t.Fatal("accepted", unsafe)
		}
	}
	actual := `{"formatVersion":1,"components":[
 {"uid":"org.lwjgl3","version":"3.4.3-mojang","dependencyOnly":true},
 {"uid":"net.minecraft","version":"26.3","cachedRequires":[{"uid":"org.lwjgl3","suggests":"3.4.3-mojang"}]},
 {"uid":"net.fabricmc.intermediary","version":"26.3","dependencyOnly":true},
 {"uid":"net.fabricmc.fabric-loader","version":"0.20.1","cachedVersion":"0.20.1"}]}`
	verify := func(v string) bool { return samePackMetadata("mmc-pack.json", []byte(v), plan["mmc-pack.json"].data) }
	if !verify(actual) {
		t.Fatal("Prism launch metadata")
	}
	for _, bad := range []string{strings.Replace(actual, "org.lwjgl3", "extra", 1), strings.Replace(actual, "26.3", "26.4", 1), strings.ReplaceAll(actual, "0.20.1", "0.20.0"), strings.Replace(actual, "3.4.3-mojang", "../extra", 1), strings.Replace(actual, "true", "false", 1)} {
		if verify(bad) {
			t.Fatal("unexpected component accepted")
		}
	}
}

func TestGeneratedNestedDependencies(t *testing.T) {
	jar := func(name string, contents []byte) []byte {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		f, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write(contents); e != nil {
			t.Fatal(e)
		}
		if e = z.Close(); e != nil {
			t.Fatal(e)
		}
		return buf.Bytes()
	}
	dll := []byte("test data only")
	payload := jar("META-INF/jarjar/app.jar", jar("gpu-detect-jni.dll", dll))
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	if e = root.MkdirAll("minecraft/mods", 0700); e != nil {
		t.Fatal(e)
	}
	const name = "minecraft/mods/verified.jar"
	if e = root.WriteFile(name, payload, 0600); e != nil {
		t.Fatal(e)
	}
	plan := packPlan{name: {remote: &packcheck.Entry{Size: int64(len(payload))}}}
	for _, d := range [][]byte{dll, []byte("unknown content")} {
		got := verifyPackCache(t.Context(), root, plan, map[string]bool{fmt.Sprintf("%x", sha512.Sum512(d)): true})
		if got != bytes.Equal(d, dll) {
			t.Fatal("nested content verification")
		}
	}
}
