package launcher

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	fabricTestLoader = "0.18.4"
	fabricTestASM    = "org.ow2.asm:asm:9.9"
	fabricTestMixin  = "net.fabricmc:sponge-mixin:0.16.5+mixin.0.8.7"
)

// fabricTest is a planned vanilla command and a stand-in for Fabric's servers.
type fabricTest struct {
	launchTestPlan
	cmd     launchCommand
	profile string // address
	files   map[string]string
	calls   []string
}

func (f *fabricTest) RoundTrip(r *http.Request) (*http.Response, error) {
	url := r.URL.String()
	f.calls = append(f.calls, url)
	body, ok := f.files[url]
	status := http.StatusOK
	if !ok {
		status = http.StatusNotFound
	}
	header := http.Header{}
	if target, redirect := strings.CutPrefix(body, "redirect "); redirect {
		status = http.StatusFound
		header.Set("Location", target)
	}
	return &http.Response{StatusCode: status, Header: header, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func fabricTestURL(name string) string {
	part := strings.Split(name, ":")
	return "https://maven.fabricmc.net/" + strings.ReplaceAll(part[0], ".", "/") + "/" + part[1] + "/" + part[2] + "/" + part[1] + "-" + part[2] + ".jar"
}

// fabricTestJar is the cache path of a library whose content is its name.
func (f *fabricTest) jar(name string) string {
	return filepath.Join(f.cache, fmt.Sprintf("%x.jar", sha1.Sum([]byte(name))))
}

// newFabricTest plans 1.x releases with a vanilla copy of ASM to replace.
func newFabricTest(t *testing.T, goos, game string) *fabricTest {
	t.Helper()
	log4j, arguments := "2.24.1", launchTest1214
	if strings.HasPrefix(game, "26.") {
		log4j, arguments = "2.26.0", launchTest2641
	}
	f := &fabricTest{files: map[string]string{}}
	f.launchTestPlan = newLaunchTest(t, goos, game, log4j, arguments, strings.NewReplacer(
		"test:library:1", "org.ow2.asm:asm:9.3", "test/library/1/library-1.jar", "org/ow2/asm/asm/9.3/asm-9.3.jar").Replace)
	var err error
	if f.cmd, err = f.plan(); err != nil {
		t.Fatal(err)
	}

	var libraries []string
	for _, name := range []string{fabricTestASM, fabricTestMixin} {
		libraries = append(libraries, fmt.Sprintf(`{"name":%q,"url":"https://maven.fabricmc.net/","md5":"x","sha1":"%x","sha256":"%x","sha512":"x","size":%d}`,
			name, sha1.Sum([]byte(name)), sha256.Sum256([]byte(name)), len(name)))
		f.files[fabricTestURL(name)] = name
	}
	plain := []string{"net.fabricmc:fabric-loader:" + fabricTestLoader}
	if strings.HasPrefix(game, "1.") {
		plain = append([]string{"net.fabricmc:intermediary:" + game}, plain...)
	}
	for _, name := range plain {
		libraries = append(libraries, fmt.Sprintf(`{"name":%q,"url":"https://maven.fabricmc.net/"}`, name))
		f.files[fabricTestURL(name)] = name
		f.files[fabricTestURL(name)+".sha1"] = fmt.Sprintf("%x\n", sha1.Sum([]byte(name)))
	}
	f.profile = "https://meta.fabricmc.net/v2/versions/loader/" + game + "/" + fabricTestLoader + "/profile/json"
	f.files[f.profile] = fmt.Sprintf(`{"id":"fabric-loader-%s-%s","inheritsFrom":%q,"releaseTime":"2025-01-01T00:00:00+0000","time":"2025-01-01T00:00:00+0000",`+
		`"type":"release","mainClass":"net.fabricmc.loader.impl.launch.knot.KnotClient",`+
		`"arguments":{"game":[],"jvm":["-DFabricMcEmu= net.minecraft.client.main.Main "]},"libraries":[%s]}`,
		fabricTestLoader, game, game, strings.Join(libraries, ","))
	return f
}

func (f *fabricTest) add(ctx context.Context, loader string) (launchCommand, error) {
	return addFabricFor(f.goos, f.goarch, ctx, f.cache, f.client, loader, f.cmd, f)
}

// refuse expects an error that reveals neither the account nor local paths.
func (f *fabricTest) refuse(t *testing.T, ctx context.Context, loader string) {
	t.Helper()
	got, err := f.add(ctx, loader)
	if err == nil {
		t.Fatal("accepted")
	}
	if got.program != "" || got.args != nil || got.dir != "" {
		t.Error("returned a command with an error")
	}
	for _, private := range []string{launchTestToken, "Player_1", f.cache, f.gameDir, "evil"} {
		if strings.Contains(err.Error(), private) {
			t.Errorf("error reveals %q", private)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(f.cache, "*.part")); len(left) != 0 {
		t.Errorf("left behind %q", left)
	}
}

func TestAddFabric(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		for _, game := range []string{"1.21.4", "26.4.1"} {
			t.Run(goos+" "+game, func(t *testing.T) {
				f := newFabricTest(t, goos, game)
				before := slices.Clone(f.cmd.args)
				got, err := f.add(t.Context(), fabricTestLoader)
				if err != nil {
					t.Fatal(err)
				}

				loader := "net.fabricmc:fabric-loader:" + fabricTestLoader
				entries := []string{f.jar(fabricTestASM), f.jar(fabricTestMixin)}
				live := []string{f.profile}
				if game == "1.21.4" {
					mappings := "net.fabricmc:intermediary:" + game
					entries = append(entries, f.jar(mappings))
					live = append(live, fabricTestURL(mappings)+".sha1")
				}
				// Vanilla's own ASM, cached as "library", must be gone.
				entries = append(entries, f.jar(loader), f.jar("log4j"), f.client.ClientPath)
				live = append(live, fabricTestURL(loader)+".sha1")
				want := slices.Clone(before)
				want[slices.Index(want, "-cp")+1] = strings.Join(entries, string(os.PathListSeparator))
				main := slices.Index(want, "net.minecraft.client.main.Main")
				want = slices.Replace(want, main, main+1, "-DFabricMcEmu= net.minecraft.client.main.Main ", "net.fabricmc.loader.impl.launch.knot.KnotClient")
				if !slices.Equal(got.args, want) {
					t.Errorf("got  %q\nwant %q", got.args, want)
				}
				if got.program != f.cmd.program || got.dir != f.cmd.dir {
					t.Errorf("got program %q in %q", got.program, got.dir)
				}
				if !slices.Equal(f.cmd.args, before) {
					t.Error("changed the vanilla command")
				}

				// A second launch checks the cache and downloads no jar again.
				f.calls = nil
				if _, err := f.add(t.Context(), fabricTestLoader); err != nil || !slices.Equal(f.calls, live) {
					t.Errorf("second launch: %v, requested %q", err, f.calls)
				}
				if err := os.WriteFile(f.jar(loader), []byte("damaged"), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := f.add(t.Context(), fabricTestLoader); err != nil {
					t.Fatal(err)
				}
				if raw, err := os.ReadFile(f.jar(loader)); err != nil || string(raw) != loader {
					t.Errorf("damaged jar was not repaired: %q, %v", raw, err)
				}
			})
		}
	}
}

func TestAddFabricRejectsProfiles(t *testing.T) {
	const maven = `"url":"https://maven.fabricmc.net/"`
	const hint = `"-DFabricMcEmu= net.minecraft.client.main.Main "`
	const mappings = `{"name":"net.fabricmc:intermediary:1.21.4",` + maven + `},`
	for name, edit := range map[string][2]string{
		"not JSON":         {`{"id"`, `{"id`},
		"other id":         {`"id":"fabric-loader-0.18.4`, `"id":"fabric-loader-0.18.3`},
		"other game":       {`"inheritsFrom":"1.21.4"`, `"inheritsFrom":"1.21.3"`},
		"main class":       {"impl.launch.knot.KnotClient", "impl.launch.knot.evil"},
		"game argument":    {`"game":[]`, `"game":["--evil"]`},
		"agent":            {hint, `"-javaagent:evil.jar"`},
		"extra argument":   {hint, hint + `,"-Devil=1"`},
		"changed hint":     {hint, `"-DFabricMcEmu= net.minecraft.client.main.Main -Devil=1"`},
		"conditional":      {hint, `{"rules":[],"value":"-Devil=1"}`},
		"argument group":   {`"game":[]`, `"game":[],"evil":[]`},
		"null arguments":   {`{"game":[],"jvm":[` + hint + `]}`, `null`},
		"legacy arguments": {`"type":"release"`, `"minecraftArguments":"--evil"`},
		"no libraries":     {`"libraries":[`, `"libraries":[],"other":[`},
		"other host":       {maven, `"url":"https://maven.fabricmc.net.evil.test/"`},
		"plain HTTP":       {maven, `"url":"http://maven.fabricmc.net/"`},
		"no host":          {maven, `"url":""`},
		"library rules":    {maven, maven + `,"rules":[]`},
		"other group":      {fabricTestASM, "evil:asm:9.9"},
		"path traversal":   {fabricTestASM, "org.ow2.asm:asm:../../evil"},
		"classifier":       {fabricTestASM, fabricTestASM + ":evil"},
		"extension":        {fabricTestASM, fabricTestASM + "@jar"},
		"bad SHA-1":        {`"sha1":"`, `"sha1":"z`},
		"bad SHA-256":      {`"sha256":"`, `"sha256":"z`},
		"negative size":    {`"size":`, `"size":-`},
		"huge size":        {`"size":`, `"size":99999999`},
		"no mappings":      {mappings, ""},
		"other mappings":   {"intermediary:1.21.4", "intermediary:1.21.3"},
		"repeated library": {mappings, mappings + mappings},
		"other loader":     {"fabric-loader:0.18.4", "fabric-loader:0.18.3"},
		"no loader":        {"net.fabricmc:fabric-loader:", "net.fabricmc:evil:"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFabricTest(t, "linux", "1.21.4")
			changed := strings.Replace(f.files[f.profile], edit[0], edit[1], 1)
			if changed == f.files[f.profile] {
				t.Fatal("profile edit changed nothing")
			}
			f.files[f.profile] = changed
			f.refuse(t, t.Context(), fabricTestLoader)
			if !slices.Equal(f.calls, []string{f.profile}) {
				t.Errorf("requested %q", f.calls)
			}
		})
	}

	t.Run("wrong mappings for a release without obfuscation", func(t *testing.T) {
		f := newFabricTest(t, "linux", "26.4.1")
		f.files[f.profile] = strings.Replace(f.files[f.profile], `"libraries":[`, `"libraries":[`+mappings, 1)
		f.refuse(t, t.Context(), fabricTestLoader)
	})
}

func TestAddFabricRejectsDownloads(t *testing.T) {
	loader := fabricTestURL("net.fabricmc:fabric-loader:" + fabricTestLoader)
	asm := fabricTestURL(fabricTestASM)
	for name, edit := range map[string]func(*fabricTest){
		"no profile":       func(f *fabricTest) { delete(f.files, f.profile) },
		"large profile":    func(f *fabricTest) { f.files[f.profile] += strings.Repeat(" ", fabricMaxProfile) },
		"moved profile":    func(f *fabricTest) { f.files[f.profile] = "redirect https://evil.test/" },
		"no jar":           func(f *fabricTest) { delete(f.files, asm) },
		"changed jar":      func(f *fabricTest) { f.files[asm] = strings.ToUpper(fabricTestASM) },
		"redirected jar":   func(f *fabricTest) { f.files[asm] = "redirect https://evil.test/" },
		"changed loader":   func(f *fabricTest) { f.files[loader] = "evil" },
		"no checksum":      func(f *fabricTest) { delete(f.files, loader+".sha1") },
		"empty checksum":   func(f *fabricTest) { f.files[loader+".sha1"] = "" },
		"checksum is HTML": func(f *fabricTest) { f.files[loader+".sha1"] = "<html>" },
		"large checksum":   func(f *fabricTest) { f.files[loader+".sha1"] += strings.Repeat(" ", fabricMaxSidecar) },
		"empty loader": func(f *fabricTest) {
			f.files[loader] = ""
			f.files[loader+".sha1"] = fmt.Sprintf("%x", sha1.Sum(nil))
		},
		"SHA-256 mismatch": func(f *fabricTest) {
			f.files[f.profile] = strings.Replace(f.files[f.profile], fmt.Sprintf("%x", sha256.Sum256([]byte(fabricTestASM))), strings.Repeat("0", 64), 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFabricTest(t, "linux", "1.21.4")
			edit(f)
			f.refuse(t, t.Context(), fabricTestLoader)
			if slices.ContainsFunc(f.calls, func(url string) bool { return strings.Contains(url, "evil") }) {
				t.Errorf("requested %q", f.calls)
			}
		})
	}

	t.Run("linked cache file", func(t *testing.T) {
		f := newFabricTest(t, "linux", "1.21.4")
		outside := filepath.Join(t.TempDir(), "asm.jar")
		if err := os.WriteFile(outside, []byte(fabricTestASM), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, f.jar(fabricTestASM)); err != nil {
			t.Skip("symlink unavailable")
		}
		f.refuse(t, t.Context(), fabricTestLoader)
	})
	t.Run("canceled", func(t *testing.T) {
		f := newFabricTest(t, "linux", "1.21.4")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		f.refuse(t, ctx, fabricTestLoader)
		if len(f.calls) != 0 {
			t.Errorf("requested %q", f.calls)
		}
	})
}

func TestAddFabricRejectsInputs(t *testing.T) {
	refuse := func(t *testing.T, f *fabricTest, loader string) {
		t.Helper()
		f.refuse(t, t.Context(), loader)
		if len(f.calls) != 0 {
			t.Errorf("requested %q", f.calls)
		}
	}
	for _, loader := range []string{"", "latest", "0.18", "0.18.4-beta.1", "0.18.4+build.1", "0.18.04", "0.11.7", "1.0.0", "../0.18.4", "0.18.4/evil", "0.18.4\n"} {
		t.Run("loader "+loader, func(t *testing.T) { refuse(t, newFabricTest(t, "linux", "1.21.4"), loader) })
	}
	t.Run("old game", func(t *testing.T) { refuse(t, newFabricTest(t, "linux", "1.13.2"), fabricTestLoader) })
	for name, edit := range map[string]func(*fabricTest){
		"empty command": func(f *fabricTest) { f.cmd = launchCommand{} },
		"other classpath": func(f *fabricTest) {
			f.cmd.args[slices.Index(f.cmd.args, "-cp")+1] += string(os.PathListSeparator) + "evil.jar"
		},
		"other main class": func(f *fabricTest) {
			f.cmd.args[slices.Index(f.cmd.args, launchMainClass)] = "evil"
		},
		"already Fabric": func(f *fabricTest) {
			cmd, err := f.add(context.Background(), fabricTestLoader)
			if err != nil {
				f.cmd = launchCommand{}
				return
			}
			f.cmd, f.calls = cmd, nil
		},
		"other cache":      func(f *fabricTest) { f.cache = filepath.Join(f.cache, "other") },
		"no cache":         func(f *fabricTest) { f.cache = "" },
		"changed metadata": func(f *fabricTest) { f.client.metadata = append(slices.Clone(f.client.metadata), ' ') },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFabricTest(t, "linux", "1.21.4")
			edit(f)
			if f.cache == "" {
				// refuse searches errors for the cache path, which "" always matches.
				if _, err := f.add(t.Context(), fabricTestLoader); err == nil || len(f.calls) != 0 {
					t.Errorf("got %v after requesting %q", err, f.calls)
				}
				return
			}
			refuse(t, f, fabricTestLoader)
		})
	}
	t.Run("long Windows command", func(t *testing.T) {
		f := newFabricTest(t, "windows", "1.21.4")
		f.cmd.args = append(f.cmd.args, strings.Repeat("x", launchMaxWindowsCommand))
		f.refuse(t, t.Context(), fabricTestLoader)
	})
}

func TestFabricGame(t *testing.T) {
	for version, want := range map[string][2]bool{
		"1.13.2": {true, false}, "1.14": {true, true}, "1.21.11": {true, true},
		"26.1": {false, true}, "26.4.1": {false, true}, "2.0": {false, false}, "25.1": {false, false},
		"26.1-snapshot-1": {false, false}, "../1.21": {false, false}, "": {false, false},
	} {
		if mapped, ok := fabricGame(version); mapped != want[0] || ok != want[1] {
			t.Errorf("%q: got %v, %v", version, mapped, ok)
		}
	}
}

func TestFabricVMWorkaround(t *testing.T) {
	for _, major := range []int{8, 21, 25} {
		f := newFabricTest(t, "linux", "1.21.4")
		f.client.JavaMajor = major
		f.files[f.profile] = strings.Replace(f.files[f.profile], `"jvm":[`, `"jvm":["-XX:+UnlockDiagnosticVMOptions","-XX:-UseBASE64Intrinsics",`, 1)
		got, err := f.add(t.Context(), fabricTestLoader)
		if err != nil {
			t.Fatal(err)
		}
		a, b := slices.Index(got.args, "-XX:+UnlockDiagnosticVMOptions"), slices.Index(got.args, "-XX:-UseBASE64Intrinsics")
		if major == 8 && (a != -1 || b != -1) || major > 8 && (a < 0 || b != a+1 || b >= slices.Index(got.args, fabricMainClass)) {
			t.Errorf("incorrect flags for Java %d", major)
		}
	}
}
