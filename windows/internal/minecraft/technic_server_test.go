package minecraft

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func technicFixture(t *testing.T, extra ...string) *zip.Reader {
	t.Helper()
	files := append([]string{
		technicLaunch, "forge", technicServer, "server", "libraries/a/a.jar", "library",
		"mods/a.jar", "mod", "mods/notes.txt", "notes", "config/a.cfg", "default", "scripts/a.zs", "script",
	}, extra...)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		w, err := z.Create(files[i])
		if err == nil {
			_, err = w.Write([]byte(files[i+1]))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTechnicPinsAndLimits(t *testing.T) {
	packs := TechnicServers()
	if len(packs) != 2 || packs[0].Name != "Tekkit 2 1.2.6" || packs[1].Name != "Hexxit II 1.6.1" {
		t.Fatal(packs)
	}
	if list := Catalog(); len(list) != 5 || list[0].Name != "Vanilla" {
		t.Fatal(list)
	}
	root := t.TempDir()
	for i, p := range packs {
		release, ok := p.Release()
		if !ok || release.Java != 8 || release.Version != "1.12.2" || p.ClientCode() != "" || !p.BundledServer() || p.Family() != "forge" {
			t.Fatal(p, release)
		}
		a := technicReleases[i].archive
		if !strings.HasPrefix(a.url, "https://servers.technicpack.net/Technic/servers/") || len(a.digest) != 64 || a.size < 200e6 {
			t.Fatal(a)
		}
		if _, err := Create(root, p.Name, p); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(p)
		var saved Pack
		if json.Unmarshal(raw, &saved) != nil || saved.technic() == nil {
			t.Fatal("pack not recognized after saving")
		}
		for _, change := range []func(*Pack){
			func(p *Pack) { p.Name += " " },
			func(p *Pack) { p.Loader = "14.23.5.2859" },
			func(p *Pack) { p.LoaderFamily = "" },
			func(p *Pack) { p.SyncCode = optimizedCode },
			func(p *Pack) { p.Mods = Presets()[1].Mods },
		} {
			bad := p
			change(&bad)
			if bad.validate() == nil {
				t.Fatal("accepted a changed pack", bad)
			}
		}
	}
	if worlds, err := Library(root); err != nil || len(worlds) != 2 {
		t.Fatal(worlds, err)
	}
	if _, ok := FindRelease("1.12.2"); ok || Vanilla("1.12.2").validate() == nil || SupportsLoader("1.12.2", "forge") || SupportsLoader("1.12.2", "fabric") {
		t.Fatal("1.12.2 is only for the pinned server packs")
	}
}

func TestTechnicInstall(t *testing.T) {
	r := &technicReleases[0]
	dir := t.TempDir()
	z := technicFixture(t, "asm/a.txt", "asm", "structures/a.nbt", "other pack", "server.properties", "online-mode=false",
		"ops.json", "[]", "whitelist.json", "[]", "eula.txt", "eula=true", "world/level.dat", "world", "LaunchServer.bat", "bat", "start.sh", "sh",
		"config/run.BAT", "bat", "mods/run.sh", "sh")
	if err := r.install(t.Context(), dir, z); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "missing"
		}
		return string(b)
	}
	for name, want := range map[string]string{
		technicLaunch: "forge", technicServer: "server", "libraries/a/a.jar": "library", "mods/a.jar": "mod", "config/a.cfg": "default",
		"scripts/a.zs": "script", "asm/a.txt": "asm", "structures/a.nbt": "missing", "server.properties": "missing", "ops.json": "missing",
		"whitelist.json": "missing", "eula.txt": "missing", "world/level.dat": "missing", "LaunchServer.bat": "missing", "start.sh": "missing",
		"config/run.BAT": "missing", "mods/run.sh": "missing", "mods/a.jar" + technicPart: "missing",
	} {
		if got := read(name); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
	write := func(name, text string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Later starts repair program files. Settings and Forge's own files stay.
	write("mods/a.jar", "bad")
	write("config/a.cfg", "edited")
	write("mods/memory_repo/b.jar", "extracted by Forge")
	write("libraries/b.jar", "extracted by Forge")
	os.Remove(filepath.Join(dir, "mods", "notes.txt"))
	if err := r.install(t.Context(), dir, z); err != nil {
		t.Fatal(err)
	}
	if read("mods/a.jar") != "mod" || read("config/a.cfg") != "edited" || read("mods/notes.txt") != "missing" || read("mods/memory_repo/b.jar") == "missing" {
		t.Fatal("wrong files after a second start")
	}
	write("mods/Extra.JAR", "extra")
	if err := r.install(t.Context(), dir, z); err == nil || !strings.Contains(err.Error(), "Extra.JAR") {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "mods", "Extra.JAR"))
	if err := technicReleases[1].install(t.Context(), dir, z); err == nil {
		t.Fatal("installed a second pack over the first")
	}
	// Setup that stopped before the marker starts over.
	os.Remove(filepath.Join(dir, technicMarker))
	write("config/a.cfg", "")
	if err := r.install(t.Context(), dir, z); err != nil || read("config/a.cfg") != "default" {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.install(ctx, t.TempDir(), z); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestTechnicUnsafeArchive(t *testing.T) {
	r := &technicReleases[0]
	for _, name := range []string{"../a.jar", "/a.jar", "C:/a.jar", `mods\..\..\a.jar`, "mods/../../a.jar", "mods/a.jar:x", "mods/A.jar", "config/con.cfg", "config/LPT1", "config/a. ", "config/a./b", "config/a?b", "ignored/../../x"} {
		dir := t.TempDir()
		if r.install(t.Context(), dir, technicFixture(t, name, "bad")) == nil {
			t.Errorf("accepted %q", name)
		}
		if list, _ := os.ReadDir(dir); len(list) != 0 {
			t.Errorf("%q left files behind", name)
		}
	}
	z := technicFixture(t, "mods/link.jar", "../../x")
	z.File[len(z.File)-1].SetMode(os.ModeSymlink | 0777)
	if r.install(t.Context(), t.TempDir(), z) == nil {
		t.Error("accepted a link")
	}
	z = technicFixture(t)
	z.File = slices.DeleteFunc(z.File, func(f *zip.File) bool { return f.Name == technicServer })
	if r.install(t.Context(), t.TempDir(), z) == nil {
		t.Error("accepted an incomplete server")
	}
}

func TestTechnicLaunch(t *testing.T) {
	root := t.TempDir()
	o := Defaults()
	o.Mode, o.Difficulty, o.RAM = "flat", "hard", 6
	w, err := CreateConfigured(root, "Tekkit", TechnicServers()[0], o)
	if err != nil {
		t.Fatal(err)
	}
	// Even a pack's own settings cannot loosen the managed server settings.
	if err = os.WriteFile(filepath.Join(w.directory(root), "server.properties"), []byte("online-mode=false\nlevel-type=BIOMESOP\nallow-flight=true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	h := New()
	h.prepare = func(context.Context, string, Pack) error { return nil }
	h.checkPort = func(netip.Addr, int) error { return nil }
	var args []string
	h.command = func(_ string, a ...string) *exec.Cmd {
		args = a
		cmd := exec.Command(os.Args[0], "-test.run=^TestMinecraftFixture$")
		cmd.Env = append(os.Environ(), "GH_MINECRAFT_FIXTURE=1")
		return cmd
	}
	opts := launchOptions(root)
	opts.World, opts.World.Players = w, opts.Players
	if err = h.Start(opts); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return h.Status().State == "running" })
	if !opts.World.CanShare(root) {
		t.Error("a running server could not be shared")
	}
	if err = h.Stop(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if err = h.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(args, []string{"-Xms512M", "-Xmx5G", "-Dlog4j2.formatMsgNoLookups=true", "-jar", technicLaunch, "nogui"}) {
		t.Fatal(args)
	}
	raw, err := os.ReadFile(filepath.Join(w.directory(root), "server.properties"))
	if err != nil {
		t.Fatal(err)
	}
	text := "\n" + string(raw)
	for _, line := range []string{"online-mode=true", "white-list=true", "enable-rcon=false", "gamemode=1", "level-type=FLAT", "difficulty=3", "allow-flight=true"} {
		if !strings.Contains(text, "\n"+line+"\n") {
			t.Errorf("missing %s", line)
		}
	}
	if strings.Contains(text, "online-mode=false") || strings.Contains(text, "minecraft\\:") {
		t.Error(text)
	}
}

func TestLegacyPlayerList(t *testing.T) {
	h, run := New(), &session{}
	h.current, h.status.State = run, "running"
	lines := &serverOutput{seen: true, listing: run.listed, player: run.present}
	const at = "[20:00:00] [Server thread/INFO] [net.minecraft.server.MinecraftServer]: "
	lines.Write([]byte(at + "There are 2/6 players online:\r\n[20:00:00] [Netty IO/INFO]: other\n" + at + "Alex, Sam_1\r\n"))
	if got, known := h.OnlinePlayers(); !known || !slices.Equal(got, []string{"Alex", "Sam_1"}) || !run.emptySince.IsZero() {
		t.Fatal(got, known)
	}
	lines.Write([]byte(at + "<Alex> There are 0/6 players online:\n"))
	if got, _ := h.OnlinePlayers(); len(got) != 2 {
		t.Fatal("chat changed the player list", got)
	}
	lines.Write([]byte(at + "There are 1/6 players online:\n" + at + "[Owner] Alex\n"))
	if _, known := h.OnlinePlayers(); known || !run.emptySince.IsZero() {
		t.Fatal("accepted an unclear list")
	}
	lines.Write([]byte(at + "There are 0/6 players online:\n" + at + "\n"))
	if got, known := h.OnlinePlayers(); !known || len(got) != 0 || run.emptySince.IsZero() {
		t.Fatal(got, known)
	}
}

// Point HARBOR_TECHNIC_ARCHIVES at a folder with tekkit-2.zip and hexxit-ii.zip
// to check the real downloads. This only extracts them. It runs no pack code.
func TestTechnicArchives(t *testing.T) {
	folder := os.Getenv("HARBOR_TECHNIC_ARCHIVES")
	if folder == "" {
		t.Skip("opt-in check of the published archives")
	}
	for i, name := range []string{"tekkit-2.zip", "hexxit-ii.zip"} {
		t.Run(name, func(t *testing.T) {
			r := &technicReleases[i]
			file := filepath.Join(folder, name)
			if !checkFile(file, r.archive) {
				t.Fatal("archive does not match its pin")
			}
			z, err := zip.OpenReader(file)
			if err != nil {
				t.Fatal(err)
			}
			defer z.Close()
			entries, err := r.plan(&z.Reader)
			if err != nil {
				for _, f := range z.File {
					if !technicPath(strings.TrimSuffix(f.Name, "/")) {
						t.Log("refused", f.Name)
					}
				}
				t.Fatal(err)
			}
			kept := map[string]bool{}
			for _, e := range entries {
				kept[e.file.Name] = true
			}
			for name := range legacyLogging {
				if kept["libraries/org/apache/logging/log4j/"+name+"/2.15.0/"+name+"-2.15.0.jar"] {
					t.Fatal("bundled logging jar must not be used")
				}
			}
			skipped, folders := []string{}, map[string]int{}
			for _, f := range z.File {
				if f.Mode().IsDir() {
					continue
				}
				if kept[f.Name] {
					top, _, _ := strings.Cut(f.Name, "/")
					folders[top]++
				} else {
					skipped = append(skipped, f.Name)
				}
				if f.Name == "server.properties" || strings.Contains(f.Name, "log4j-core") || strings.HasPrefix(f.Name, "mods/") && strings.Count(f.Name, "/") > 1 && technicCode(f.Name) {
					t.Log(f.Name, f.UncompressedSize64)
				}
				if f.Name == "server.properties" {
					b, _ := readMember(f, 1<<20)
					t.Logf("%s", b)
				}
			}
			t.Log("installed", folders)
			t.Log("left in the archive", skipped)
			dir := t.TempDir()
			for range 2 {
				start := time.Now()
				if err := r.install(t.Context(), dir, &z.Reader); err != nil {
					t.Fatal(err)
				}
				if err := prepareTechnicLogging(t.Context(), dir); err != nil {
					t.Fatal(err)
				}
				t.Log("setup took", time.Since(start).Round(time.Millisecond))
			}
			jar, err := zip.OpenReader(filepath.Join(dir, technicLaunch))
			if err != nil {
				t.Fatal(err)
			}
			defer jar.Close()
			for _, f := range jar.File {
				if f.Name != "META-INF/MANIFEST.MF" {
					continue
				}
				b, _ := readMember(f, 1<<20)
				text := strings.ReplaceAll(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n ", "")
				for _, line := range strings.Split(text, "\n") {
					list, ok := strings.CutPrefix(line, "Class-Path: ")
					if !ok {
						continue
					}
					t.Log(line)
					for _, need := range strings.Fields(list) {
						if !regular(filepath.Join(dir, filepath.FromSlash(path.Clean(need)))) {
							t.Error("missing library", need)
						}
					}
				}
			}
		})
	}
}
