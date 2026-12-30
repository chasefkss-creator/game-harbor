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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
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
			home := t.TempDir()
			id, e := installClientPackWithRetry(t.Context(), client, dir, v.game, p, func(n, m int) { done = n }, home)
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
			choices := matchingProfiles(dir, profileTarget{game: v.game, loader: p.Loader, version: p.LoaderVersion, digest: p.Digest})
			if len(choices) != 1 || choices[0].ID != id || !choices[0].VerifiedRelease {
				t.Fatal("new profile missing from picker", choices)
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
		if extra == "retry" && n == "quiet.jar.disabled" {
			item.Hashes.SHA1 = fmt.Sprintf("%x", sha1.Sum([]byte("hush")))
			item.Hashes.SHA512 = fmt.Sprintf("%x", sha512.Sum512([]byte("hush")))
		}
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

const playedJavaFacts = "JavaArchitecture=64\nJavaRealArchitecture=amd64\nJavaVersion=25.0.5.1\nJavaSignature=451d1c739b8cc4bdfb324f6d4f849609492d4175\nJavaVendor=Microsoft\n"

func TestPlayedJavaFacts(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("APPDATA", data)
	exe := "java"
	if runtime.GOOS == "windows" {
		exe = "javaw.exe"
	}
	managed := filepath.Join(managedPrismHome(), "java", "java-runtime-epsilon", "bin", exe)
	custom := filepath.Join(data, "custom", "bin", exe)
	for _, file := range []string{managed, custom} {
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("test data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := planClientPack("26.3", installFixture(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	want := plan["instance.cfg"].data
	accepts := func(extra string) bool {
		return samePackMetadata("instance.cfg", []byte(string(want)+extra), want)
	}
	java := func(path string) string {
		return "AutomaticJava=true\nOverrideJavaLocation=true\nJavaPath=" + filepath.ToSlash(path) + "\n"
	}
	for _, good := range []string{playedJavaFacts, java(managed) + playedJavaFacts, strings.ReplaceAll(java(managed)+playedJavaFacts, "\n", "\r\n"), "JavaVersion=1.8.0_202\nJavaVendor=Oracle Corporation\n", "JavaVersion=21.0.6+7-LTS\n"} {
		if !accepts(good) {
			t.Fatal("rejected Java facts", good)
		}
	}
	// Facts never vouch for a custom runtime or an incomplete override.
	for _, bad := range []string{java(custom), "JavaPath=" + filepath.ToSlash(custom) + "\n", "OverrideJavaLocation=true\n", strings.Replace(java(managed), "AutomaticJava=true\n", "", 1), strings.Replace(java(managed), "AutomaticJava=true", "AutomaticJava=false", 1)} {
		if accepts(bad + playedJavaFacts) {
			t.Fatal("facts bypassed runtime check", bad)
		}
	}
	for _, bad := range []string{
		"JavaArchitecture=", "JavaArchitecture=128", "JavaRealArchitecture=../amd64", "JavaRealArchitecture=other",
		"JavaVersion=", "JavaVersion=latest", "JavaVersion=25/../bin", "JavaVersion=25 -javaagent:x.jar", "JavaVersion=25.", "JavaVersion=" + strings.Repeat("1", 40),
		"JavaSignature=", "JavaSignature=abcdef", "JavaSignature=" + strings.Repeat("g", 40), "JavaSignature=" + strings.Repeat("a", 41),
		"JavaVendor=", "JavaVendor=../Microsoft", "JavaVendor=$INST_JAVA", "JavaVendor=" + strings.Repeat("a", 97),
		"JavaArchitecture=64\nJavaArchitecture=64", "javaversion=25", "JavaVersion =25", "JavaHome=C:/java", "JavaUnknown=1", "[Other]\nJavaVersion=25",
	} {
		if accepts(bad + "\n") {
			t.Fatal("accepted", bad)
		}
	}
	if err := os.Remove(managed); err != nil {
		t.Fatal(err)
	}
	if accepts(java(managed) + playedJavaFacts) {
		t.Fatal("facts replaced a missing runtime")
	}
	t.Run("linked", func(t *testing.T) {
		if err := os.Symlink(custom, managed); err != nil {
			t.Skip("symlink unavailable", err)
		}
		if accepts(java(managed) + playedJavaFacts) {
			t.Fatal("facts accepted a linked runtime")
		}
	})
}

func TestPlayedRealmsState(t *testing.T) {
	info := installFixture(t, "")
	plan, err := planClientPack("26.3", info)
	if err != nil {
		t.Fatal(err)
	}
	const state = "minecraft/realms_persistence.json"
	for _, name := range []string{state, "realms_persistence.json", "minecraft/other.json", "minecraft/mods/realms_persistence.json", state + ".jar", "minecraft/mods/realms_persistence.jar", "linked"} {
		t.Run(strings.ReplaceAll(name, "/", "_"), func(t *testing.T) {
			packs := t.TempDir()
			var calls atomic.Int32
			client := &http.Client{Transport: packTestSource(func(*http.Request) *http.Response {
				calls.Add(1)
				return &http.Response{StatusCode: 200, ContentLength: 4, Body: io.NopCloser(strings.NewReader("demo"))}
			})}
			id, err := installClientPack(t.Context(), client, packs, "26.3", info, nil)
			if err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(filepath.Join(packs, id))
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if err := root.WriteFile("instance.cfg", append(bytes.Clone(plan["instance.cfg"].data), playedJavaFacts...), 0600); err != nil {
				t.Fatal(err)
			}
			if !reusablePack(t.Context(), root, plan) {
				t.Fatal("baseline played profile")
			}
			if name == "linked" {
				if err := root.Symlink("options.txt", state); err != nil {
					t.Skip("symlink unavailable", err)
				}
			} else if err := root.WriteFile(name, []byte(`{"newsLink":"https://example.invalid","hasUnreadNews":false}`), 0600); err != nil {
				t.Fatal(err)
			}
			for _, direct := range []bool{false, true} {
				if checkPack(t.Context(), root, plan, direct) != (name == state) {
					t.Fatal("wrong reuse decision", name, direct)
				}
			}
			next, err := installClientPack(t.Context(), client, packs, "26.3", info, nil)
			if err != nil || (next == id) != (name == state) || calls.Load() != 2 {
				t.Fatal("wrong profile selected", next, err, calls.Load())
			}
		})
	}
	if packSettingsPath("realms_persistence.json") {
		t.Fatal("publisher can supply Realms state")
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

func TestInvitationDownloadResume(t *testing.T) {
	for _, kind := range []string{"cancel", "network", "corrupt", "old-profile"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			home, instances := t.TempDir(), t.TempDir()
			info := installFixture(t, "retry")
			firstName := retryBlob(&info.Files[0])
			cache := filepath.Join(home, retryDirectory)
			source := filepath.Join(instances, "GameHarbor-"+info.Digest[:16]+"-"+strings.Repeat("A", 26), "minecraft", "mods", "demo.jar")
			if kind == "old-profile" {
				// This is an unusable profile, but the matching mod can still
				// satisfy a local copy. Never persist its data in the cache.
				if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(source, []byte("demo"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			response := func(data string) *http.Response {
				return &http.Response{StatusCode: 200, ContentLength: -1, Body: io.NopCloser(strings.NewReader(data))}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan struct{})
			first := &http.Client{Transport: packTestSource(func(q *http.Request) *http.Response {
				if strings.HasSuffix(q.URL.Path, "demo.jar") {
					return response("demo")
				}
				select {
				case <-done:
				case <-q.Context().Done():
				case <-time.After(4 * time.Second):
					t.Error("first file did not finish")
				}
				return response("hu") // incomplete transfer, never cache the prefix
			})}
			id, err := installClientPackWithRetry(ctx, first, instances, "26.3", info, func(n, m int) {
				if n == 1 {
					if kind != "network" {
						cancel()
					}
					close(done)
				}
			}, home)
			if id != "" || err == nil || kind != "network" && !errors.Is(err, context.Canceled) {
				t.Fatal("partial install", id, err)
			}
			entries, e := os.ReadDir(instances)
			if e != nil || kind != "old-profile" && len(entries) > 0 || kind == "old-profile" && len(entries) != 1 {
				t.Fatal("unexpected instance after cancellation", entries, e)
			}
			files, e := os.ReadDir(cache)
			if e != nil {
				t.Fatal(e)
			}
			if kind == "old-profile" {
				if len(files) != 0 {
					t.Fatal("local profile copied to retry cache", files)
				}
				if b, e := os.ReadFile(source); e != nil || string(b) != "demo" {
					t.Fatal("prior profile changed", e)
				}
				return
			}
			if len(files) != 1 || files[0].Name() != firstName {
				t.Fatal("expected one opaque retry file", files)
			}
			location := filepath.Join(cache, firstName)
			if b, e := os.ReadFile(location); e != nil || string(b) != "demo" {
				t.Fatal("wrong cached content", e)
			}
			if runtime.GOOS != "windows" {
				st, e := os.Stat(location)
				if e != nil || st.Mode().Perm()&0177 != 0 {
					t.Fatal("cache executable or shared", e)
				}
			}
			if kind == "corrupt" {
				if e := os.WriteFile(location, []byte("evil"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			var demo, quiet atomic.Int32
			next := &http.Client{Transport: packTestSource(func(q *http.Request) *http.Response {
				if strings.HasSuffix(q.URL.Path, "demo.jar") {
					demo.Add(1)
					return response("demo")
				}
				quiet.Add(1)
				return response("hush")
			})}
			// Simulate fresh approval after the prior task has gone away.
			id, err = installClientPackWithRetry(t.Context(), next, instances, "26.3", installFixture(t, "retry"), nil, home)
			if err != nil || id == "" || quiet.Load() != 1 || kind == "corrupt" && demo.Load() != 1 || kind != "corrupt" && demo.Load() != 0 {
				t.Fatal("wrong payloads fetched on retry", id, err, demo.Load(), quiet.Load())
			}
			for key, want := range map[string]string{"demo.jar": "demo", "quiet.jar.disabled": "hush"} {
				if b, e := os.ReadFile(filepath.Join(instances, id, "minecraft", "mods", key)); e != nil || string(b) != want {
					t.Fatal("invalid installed data", key, e)
				}
			}
			if files, e := os.ReadDir(cache); e != nil || len(files) != 0 {
				t.Fatal("completed install left cached data", files, e)
			}
		})
	}
}

func TestRetryCacheScopeAndLimits(t *testing.T) {
	home, instances := t.TempDir(), t.TempDir()
	plan, e := planClientPack("26.3", installFixture(t, "retry"))
	if e != nil {
		t.Fatal(e)
	}
	if c := openPackRetry(instances, instances, plan); c != nil {
		c.close(false)
		t.Fatal("cache in Prism directory")
	}
	over := packPlan{}
	for i := range 9 {
		e := &packcheck.Entry{Size: 256 << 20}
		e.Hashes.SHA512 = fmt.Sprintf("%0128x", i)
		over[fmt.Sprint(i)] = packFile{remote: e}
	}
	if c := openPackRetry(home, instances, over); c != nil {
		c.close(false)
		t.Fatal("accepted over-budget cache")
	}
	c := openPackRetry(home, instances, plan)
	if c == nil {
		t.Fatal("cache unavailable")
	}
	if other := openPackRetry(home, instances, plan); other != nil {
		other.close(false)
		t.Fatal("concurrent writer")
	}
	demo := *plan["minecraft/mods/demo.jar"].remote
	file := retryBlob(&demo)
	if e := c.dir.WriteFile(file, []byte("demo"), 0600); e != nil {
		t.Fatal(e)
	}
	demo.Hashes.SHA1 = strings.Repeat("0", 40)
	if c.reuse(t.Context(), &demo, io.Discard) {
		t.Fatal("ignored second hash")
	}
	if _, e := c.dir.Lstat(file); !os.IsNotExist(e) {
		t.Fatal("corrupt file retained")
	}
	if e := c.dir.WriteFile(file, []byte("demo"), 0600); e != nil {
		t.Fatal(e)
	}
	c.close(false)
	delete(plan, "minecraft/mods/demo.jar")
	c = openPackRetry(home, instances, plan)
	if c == nil {
		t.Fatal("cannot switch packs")
	}
	defer c.close(false)
	if _, e := c.dir.Lstat(file); !os.IsNotExist(e) {
		t.Fatal("unrelated payload retained")
	}
}

func TestRetryCacheRefusesLinks(t *testing.T) {
	plan, e := planClientPack("26.3", installFixture(t, "retry"))
	if e != nil {
		t.Fatal(e)
	}
	for _, kind := range []string{"directory", "marker", "blob", "temporary"} {
		t.Run(kind, func(t *testing.T) {
			home, instances, outside := t.TempDir(), t.TempDir(), t.TempDir()
			path := filepath.Join(home, retryDirectory)
			real := filepath.Join(outside, "personal")
			if e := os.WriteFile(real, []byte("demo"), 0600); e != nil {
				t.Fatal(e)
			}
			target := outside
			if kind != "directory" {
				if e := os.Mkdir(path, 0700); e != nil {
					t.Fatal(e)
				}
				target = real
				file := map[string]string{"marker": retryMarker, "temporary": retryTemp, "blob": retryBlob(plan["minecraft/mods/demo.jar"].remote)}[kind]
				path = filepath.Join(path, file)
			}
			if e := os.Symlink(target, path); e != nil {
				t.Skip("symlink unavailable", e)
			}
			if c := openPackRetry(home, instances, plan); c != nil {
				c.close(false)
				t.Fatal("linked cache accepted")
			}
			if b, e := os.ReadFile(real); e != nil || string(b) != "demo" {
				t.Fatal("external file changed", e)
			}
			if st, e := os.Lstat(path); e != nil || st.Mode()&os.ModeSymlink == 0 {
				t.Fatal("link removed", e)
			}
			if names, e := os.ReadDir(outside); e != nil || len(names) != 1 {
				t.Fatal("cache escaped", e)
			}
		})
	}
}

func TestRetryCacheDoesNotModifyLinkedFiles(t *testing.T) {
	home, instances, outside := t.TempDir(), t.TempDir(), t.TempDir()
	info := installFixture(t, "retry")
	cache := filepath.Join(home, retryDirectory)
	if err := os.Mkdir(cache, 0700); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(outside, "personal")
	if err := os.WriteFile(external, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(external, filepath.Join(cache, retryBlob(&info.Files[0]))); err != nil {
		t.Skip("hard links unavailable", err)
	}
	client := &http.Client{Transport: packTestSource(func(q *http.Request) *http.Response {
		data := "demo"
		if strings.HasSuffix(q.URL.Path, "quiet.jar") {
			data = "hush"
		}
		return &http.Response{StatusCode: 200, ContentLength: 4, Body: io.NopCloser(strings.NewReader(data))}
	})}
	id, err := installClientPackWithRetry(t.Context(), client, instances, "26.3", info, nil, home)
	if id == "" || err != nil {
		t.Fatal("cache prevented fresh download", err)
	}
	if b, err := os.ReadFile(external); err != nil || string(b) != "keep" {
		t.Fatal("modified an external hardlink", err)
	}
	if b, err := os.ReadFile(filepath.Join(instances, id, "minecraft", "mods", "demo.jar")); err != nil || string(b) != "demo" {
		t.Fatal("trusted unverified hardlink data", err)
	}
}

func TestRetryAfterForcedExit(t *testing.T) {
	const child = "GH_PACK_RETRY_CHILD"
	root := os.Getenv(child)
	isChild := root != ""
	if !isChild {
		root = t.TempDir()
	}
	home, prism := filepath.Join(root, "home"), filepath.Join(root, "instances")
	info := installFixture(t, "retry")
	if !isChild {
		if err := os.Mkdir(home, 0700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRetryAfterForcedExit$")
		cmd.Env = append(os.Environ(), child+"="+root)
		output, err := cmd.CombinedOutput()
		var status *exec.ExitError
		if !errors.As(err, &status) || status.ExitCode() != 97 {
			t.Fatalf("unexpected child result %v: %s", err, output)
		}
		// A legacy marker from a crashed old build must not impose a cooldown.
		if err := os.WriteFile(filepath.Join(home, retryDirectory, retryMarker), nil, 0600); err != nil {
			t.Fatal(err)
		}
		for _, entry := range mustReadRetryDir(t, prism) {
			if _, e := os.Stat(filepath.Join(prism, entry.Name(), "instance.cfg")); !os.IsNotExist(e) {
				t.Fatal("discoverable half-installation")
			}
		}
	}
	var fetched atomic.Int32
	client := &http.Client{Transport: packTestSource(func(q *http.Request) *http.Response {
		body := "demo"
		if strings.HasSuffix(q.URL.Path, "quiet.jar") {
			if isChild {
				<-q.Context().Done()
			}
			body = "hush"
		}
		fetched.Add(1)
		return &http.Response{StatusCode: 200, ContentLength: 4, Body: io.NopCloser(strings.NewReader(body))}
	})}
	id, err := installClientPackWithRetry(t.Context(), client, prism, "26.3", info, func(n, m int) {
		if isChild && n == 1 {
			os.Exit(97)
		} // exit with the OS lock held, bypassing defers
	}, home)
	if isChild || err != nil || id == "" || fetched.Load() != 1 {
		t.Fatal("verified file not resumed immediately", id, err, fetched.Load())
	}
}

func mustReadRetryDir(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestRetrySpaceBudget(t *testing.T) {
	home, prism := t.TempDir(), t.TempDir()
	info := installFixture(t, "retry")
	plan, err := planClientPack("26.3", info)
	if err != nil {
		t.Fatal(err)
	}
	c := openPackRetry(home, prism, plan)
	if c == nil {
		t.Fatal("cache not opened")
	}
	defer c.close(true)
	const size = 512 << 20
	name := retryBlob(&info.Files[0])
	if err := c.dir.WriteFile(name, []byte("demo"), 0600); err != nil {
		t.Fatal(err)
	}
	c.checkSpace(size, size+128<<20, 3*size)
	if c.write || !c.reuse(t.Context(), &info.Files[0], io.Discard) {
		t.Fatal("insufficient for duplicate payloads, but room to reuse an existing file")
	}
	c.checkSpace(size, 3*size, size/2)
	if c.write {
		t.Fatal("cache volume under pressure")
	}
	c.checkSpace(size, size/2, 3*size)
	if c.write || c.reuse(t.Context(), &info.Files[0], io.Discard) {
		t.Fatal("old cache still consuming staging space")
	}
	c.checkSpace(size, 3*size, 3*size)
	if !c.write {
		t.Fatal("sufficient space rejected")
	}
}

type fullRetryDisk struct{}

func (fullRetryDisk) Read([]byte) (int, error) {
	return 0, &os.PathError{Op: "write", Path: "test", Err: syscall.ENOSPC}
}

func TestRetryDiskFullFallback(t *testing.T) {
	for _, alwaysFull := range []bool{true, false} {
		t.Run(fmt.Sprint("always-full-", alwaysFull), func(t *testing.T) {
			home, prism := t.TempDir(), t.TempDir()
			var attempt atomic.Int32
			ready := []chan struct{}{make(chan struct{}), make(chan struct{})}
			client := &http.Client{Transport: packTestSource(func(q *http.Request) *http.Response {
				var src io.Reader = strings.NewReader("demo")
				if strings.HasSuffix(q.URL.Path, "quiet.jar") {
					n := attempt.Load()
					if n > 2 {
						t.Error("too many attempts")
						return &http.Response{StatusCode: 404, Body: http.NoBody}
					}
					select {
					case <-ready[n-1]:
					case <-q.Context().Done():
					case <-time.After(4 * time.Second):
						t.Error("first download never completed")
					}
					if n == 1 || alwaysFull {
						src = fullRetryDisk{}
					} else {
						src = strings.NewReader("hush")
					}
				}
				return &http.Response{StatusCode: 200, ContentLength: 4, Body: io.NopCloser(src)}
			})}
			id, err := installClientPackWithRetry(t.Context(), client, prism, "26.3", installFixture(t, "retry"), func(n, m int) {
				if n == 0 {
					attempt.Add(1)
				}
				if n == 1 && attempt.Load() <= 2 {
					if attempt.Load() == 2 {
						items, e := os.ReadDir(filepath.Join(home, retryDirectory))
						if e != nil || len(items) != 0 {
							t.Error("cache remained during second attempt", items, e)
						}
					}
					close(ready[attempt.Load()-1])
				}
			}, home)
			if attempt.Load() != 2 {
				t.Fatal("expected exactly one fallback", attempt.Load(), err)
			}
			if alwaysFull {
				if !errors.Is(err, syscall.ENOSPC) || id != "" || len(mustReadRetryDir(t, prism)) != 0 {
					t.Fatal("broken disk-full fallback", id, err)
				}
			} else if id == "" || err != nil {
				t.Fatal("uncached retry failed", id, err)
			}
		})
	}
}

func TestDirectFabricRelaunch(t *testing.T) {
	root := t.TempDir()
	p := installFixture(t, "")
	client := &http.Client{Transport: packTestSource(func(r *http.Request) *http.Response {
		return &http.Response{StatusCode: 200, ContentLength: 4, Body: io.NopCloser(strings.NewReader("demo"))}
	})}
	install := func(direct bool) string {
		t.Helper()
		id, err := installPackWithRetry(t.Context(), client, root, "26.3", p, nil, "", direct)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := install(true)
	game := filepath.Join(root, first, "minecraft")
	write := func(name string) {
		f := filepath.Join(game, name)
		if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("saved"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".fabric/processedMods/mixinextras.jar")
	write(".fabric/remappedJars/1.21/client-intermediary.jar")
	write("saves/home/level.dat")
	write("options.txt")
	if install(true) != first {
		t.Fatal("lost played profile")
	}
	if _, err := os.Lstat(filepath.Join(game, ".fabric")); !os.IsNotExist(err) {
		t.Fatal("reused unverified generated code")
	}
	for _, name := range []string{"saves/home/level.dat", "options.txt"} {
		if data, err := os.ReadFile(filepath.Join(game, name)); err != nil || string(data) != "saved" {
			t.Fatal(name)
		}
	}
	retired := func() []string {
		t.Helper()
		matches, err := filepath.Glob(filepath.Join(root, ".retired-fabric-*"))
		if err != nil {
			t.Fatal(err)
		}
		return matches
	}
	if len(retired()) != 1 {
		t.Fatal("missing original cache")
	}
	original := retired()[0]
	const processed = "processedMods/mixinextras.jar"
	const remapped = "remappedJars/1.21/client-intermediary.jar"
	for i := range 5 {
		write(".fabric/" + processed)
		write(".fabric/" + remapped)
		when := time.Unix(1000+int64(i), 0)
		if err := os.Chtimes(filepath.Join(game, ".fabric", processed), when, when); err != nil {
			t.Fatal(err)
		}
		if install(true) != first || len(retired()) != 1 || retired()[0] != original {
			t.Fatal("kept duplicate cache or replaced original", retired())
		}
	}
	write(".fabric/" + processed)
	write(".fabric/" + remapped)
	write(".fabric/processedMods/notes.txt")
	if err := os.WriteFile(filepath.Join(game, ".fabric", processed), []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if install(true) != first || len(retired()) != 2 {
		t.Fatal("lost changed cache", retired())
	}
	for _, dir := range retired() {
		want := "saved"
		if dir != original {
			want = "other"
			if _, err := os.Lstat(filepath.Join(dir, remapped)); !os.IsNotExist(err) {
				t.Fatal("kept duplicate alongside changed files")
			}
			if b, err := os.ReadFile(filepath.Join(dir, "processedMods/notes.txt")); err != nil || string(b) != "saved" {
				t.Fatal("lost unknown file")
			}
		} else if b, err := os.ReadFile(filepath.Join(dir, remapped)); err != nil || string(b) != "saved" {
			t.Fatal("lost remapped jar")
		}
		if b, err := os.ReadFile(filepath.Join(dir, processed)); err != nil || string(b) != want {
			t.Fatal("lost distinct processed jar")
		}
	}
	write(".fabric/processedMods/mixinextras.jar")
	write("mods/extra.jar")
	if install(true) == first {
		t.Fatal("unreviewed mod accepted")
	}
	if _, err := os.Stat(filepath.Join(game, ".fabric")); err != nil {
		t.Fatal("modified rejected profile")
	}
}

func TestRetireFabricPreservesLegacyAndLinks(t *testing.T) {
	packs := t.TempDir()
	root, err := os.OpenRoot(packs)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const id = "GameHarbor-aaaaaaaaaaaaaaaa-ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	const old = id + "/minecraft/.fabric"
	const legacy = ".retired-fabric-ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	const jar = "processedMods/a.jar"
	write := func(dir string) {
		t.Helper()
		if err := root.MkdirAll(dir+"/processedMods", 0700); err != nil {
			t.Fatal(err)
		}
		if err := root.WriteFile(dir+"/"+jar, []byte("same"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	retire := func() {
		t.Helper()
		entries, err := os.ReadDir(packs)
		if err != nil {
			t.Fatal(err)
		}
		if err := retireFabric(t.Context(), root, id, entries); err != nil {
			t.Fatal(err)
		}
	}
	write(legacy)
	write(old)
	retire()
	entries, err := os.ReadDir(packs)
	if err != nil || len(entries) != 3 {
		t.Fatal("used legacy retirement for cleanup", entries, err)
	}
	if err := root.MkdirAll(old+"/processedMods", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(old+"/processedMods/keep", []byte("same"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("keep", old+"/"+jar); err != nil {
		t.Skip(err)
	}
	retire()
	matches, err := filepath.Glob(filepath.Join(packs, ".retired-fabric-*", jar))
	if err != nil || len(matches) != 3 {
		t.Fatal("removed linked or legacy file", matches, err)
	}
	links := 0
	for _, name := range matches {
		if target, err := os.Readlink(name); err == nil && target == "keep" {
			links++
		}
		if b, err := os.ReadFile(name); err != nil || string(b) != "same" {
			t.Fatal("changed retired data", name, err)
		}
	}
	if links != 1 {
		t.Fatal("failed to preserve link")
	}
}
