package minecraft

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInvalidCertificateTime(t *testing.T) {
	failure := fmt.Errorf("fetch: %w", x509.CertificateInvalidError{Reason: x509.Expired})
	if !strings.Contains(downloadFailure(failure, "network").Error(), "clock") || downloadFailure(fmt.Errorf("offline"), "network").Error() != "network" {
		t.Fatal("certificate help")
	}
}
func TestVerifiedDownload(t *testing.T) {
	payload := []byte("verified fixture")
	bad := false
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		hits++
		if bad {
			_, _ = out.Write([]byte("modified fixture"))
			return
		}
		_, _ = out.Write(payload)
	}))
	defer server.Close()
	dir := t.TempDir()
	meta := artifact{url: server.URL, size: int64(len(payload)), digest: fmt.Sprintf("%x", sha256.Sum256(payload))}
	if err := prepareJar(context.Background(), dir, meta, server.Client()); err != nil {
		t.Fatal(err)
	}
	if err := prepareJar(context.Background(), dir, meta, server.Client()); err != nil || hits != 1 {
		t.Fatalf("cache use: %v, hits %d", err, hits)
	}
	bad = true
	meta.digest = strings.Repeat("a", 64)
	if err := prepareJar(context.Background(), dir, meta, server.Client()); err == nil {
		t.Fatal("accepted incorrect bytes")
	}
	got, err := os.ReadFile(filepath.Join(dir, "server.jar"))
	if err != nil || string(got) != string(payload) {
		t.Fatalf("download replaced existing cache: %v", err)
	}
}

func TestMinecraftFixture(t *testing.T) {
	if os.Getenv("GH_MINECRAFT_FIXTURE") != "1" {
		return
	}
	fmt.Println("[01:02:03] [Server thread/INFO]: Done (1.057s)! For help, type \"help\"")
	scanner := bufio.NewScanner(os.Stdin)
	var received strings.Builder
	for scanner.Scan() {
		received.WriteString(scanner.Text() + "\n")
		switch scanner.Text() {
		case "whitelist add Alex":
			_ = os.WriteFile("whitelist.json", []byte(`[{"name":"Alex","uuid":"01234567-1234-1234-1234-123456789abc"}]`), 0600)
		case "whitelist add Robin":
			_ = os.WriteFile("whitelist.json", []byte(`[{"name":"Alex","uuid":"01234567-1234-1234-1234-123456789abc"},{"name":"Robin","uuid":"11111111-1234-1234-1234-123456789abc"}]`), 0600)
		case "whitelist add Steve":
			_ = os.WriteFile("whitelist.json", []byte(`[{"name":"Alex","uuid":"01234567-1234-1234-1234-123456789abc"},{"name":"Steve","uuid":"01234567-1234-1234-1234-123456789abd"}]`), 0600)
		case "save-all flush":
			_ = os.WriteFile("saved-fixture", []byte("flush requested"), 0600)
		case "stop":
			_ = os.WriteFile("commands", []byte(received.String()), 0600)
			_ = os.WriteFile("stopped-fixture", []byte("stop requested"), 0600)
			if os.Getenv("GH_MINECRAFT_CRASH") == "1" { // Java can crash here and still exit 0.
				_ = os.MkdirAll("crash-reports", 0700)
				_ = os.WriteFile("crash-reports/crash-now-server.txt", []byte("boom"), 0600)
			} else if os.Getenv("GH_MINECRAFT_CRASH") == "thread" {
				fmt.Fprint(os.Stderr, `Exception in thread "Server Shutdown Thread" `)
			}
			os.Exit(0)
		}
	}
	os.Exit(1)
}

func TestShutdownExceptionWithoutNewline(t *testing.T) {
	var output serverOutput
	const marker = `Exception in thread "Server Shutdown Thread"`
	output.Write([]byte("[12:01:01] [Server thread/INFO]: <Alex> " + marker + "\r\n"))
	output.Write([]byte("[12:01:02] [Server Shutdown Thread/INFO] [minecraft/MinecraftServer]: Stopping server\r\n"))
	if output.shutdownError {
		t.Fatal("chat or normal shutdown treated as failure")
	}
	output.Write([]byte(marker[:20]))
	output.Write([]byte(marker[20:]))
	if !output.shutdownError {
		t.Fatal("missed split exception without newline")
	}
}

func TestShutdownExceptionPreventsGoodBackup(t *testing.T) {
	root := t.TempDir()
	h := New()
	h.prepare = func(context.Context, string, Pack) error { return nil }
	h.checkPort = func(netip.Addr, int) error { return nil }
	h.command = func(string, ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMinecraftFixture$")
		cmd.Env = append(os.Environ(), "GH_MINECRAFT_FIXTURE=1", "GH_MINECRAFT_CRASH=thread")
		return cmd
	}
	opts := launchOptions(root)
	dir := opts.World.directory(root)
	if err := h.Start(opts); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return h.Status().State == "running" })
	if err := os.MkdirAll(filepath.Join(dir, "world"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "world", "level.dat"), []byte("unverified"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.Stop(); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return h.Status().State == "failed" })
	if !strings.Contains(h.Status().Message, "shutdown error") || !opts.World.Interrupted(root) {
		t.Fatal(h.Status())
	}
	if backups, err := Backups(root); err != nil || len(backups) != 0 {
		t.Fatal(backups, err)
	}
	commands, err := os.ReadFile(filepath.Join(dir, "commands"))
	if err != nil || !strings.HasSuffix(string(commands), "save-all flush\nstop\n") {
		t.Fatalf("missing final flush before stop: %s, %v", commands, err)
	}
}

func launchOptions(dir string) Launch {
	return Launch{World: World{ID: oldID, Name: "Test", Pack: Vanilla(Version)}, DataDirectory: dir, Java: filepath.Join(dir, "fixture.exe"), Address: "192.168.50.12", Name: "Harbor", Port: 25565, Players: []string{"Alex"}}
}

func eventually(t *testing.T, condition func() bool) {
	t.Helper()
	for attempt := 0; attempt < 160; attempt++ {
		if condition() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("condition did not become true")
}

func TestProcessLifecycleAndWhitelist(t *testing.T) {
	for _, want := range []int{25565, 25567} {
		t.Run(fmt.Sprintf("port-%d", want), func(t *testing.T) {
			checkLifecycle(t, want, false)
		})
	}
}

func TestAnyoneCanJoinAfterServerIsReady(t *testing.T) {
	checkLifecycle(t, 25565, true)
}

func checkLifecycle(t *testing.T, want int, anyone bool) {
	t.Helper()
	dir := t.TempDir()
	h := New()
	h.prepare = func(context.Context, string, Pack) error { return nil }
	h.checkPort = func(_ netip.Addr, port int) error {
		if port < want {
			return fmt.Errorf("port %d in use", port)
		}
		return nil
	}
	h.command = func(_ string, args ...string) *exec.Cmd {
		if args[1] != "-Xmx5G" {
			t.Errorf("RAM: %v", args)
		}
		command := exec.Command(os.Args[0], "-test.run=^TestMinecraftFixture$")
		command.Env = append(os.Environ(), "GH_MINECRAFT_FIXTURE=1")
		return command
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		h.Stop()
		if err := h.Wait(ctx); err != nil {
			t.Error(err)
		}
	})
	opts := launchOptions(dir)
	opts.World.Anyone = anyone
	opts.World.ID = "0123456789abcdef"
	opts.World.Pack = Vanilla("26.3")
	custom := Defaults()
	custom.PVP = false
	custom.RAM = 6
	custom.Difficulty = "hard"
	custom.Players = 10
	opts.World.Options = &custom
	if anyone {
		opts.Players = nil
	}
	if err := h.Start(opts); err != nil {
		t.Fatal(err)
	}
	if err := h.Start(opts); err == nil {
		t.Fatal("allowed a second server")
	}
	eventually(t, func() bool { return h.Status().State == "running" })
	if h.Status().Address != fmt.Sprintf("192.168.50.12:%d", want) {
		t.Fatal(h.Status())
	}
	// Emulate the host approving a new guest in Friends & chat. The
	// first and third calls must recognize players already on disk.
	for _, name := range []string{"Alex", "Robin", "robin"} {
		if err := h.Approve(dir, opts.World, name); err != nil {
			t.Fatal(name, err)
		}
	}
	if !anyone && !whitelistContains(filepath.Join(opts.World.directory(dir), "whitelist.json"), []string{"Alex", "Robin"}) {
		t.Fatal("invite returned before Minecraft confirmed the guest")
	}
	if err := h.Save(); err != nil {
		t.Fatal(err)
	}
	world := opts.World.directory(dir)
	properties, err := os.ReadFile(filepath.Join(world, "server.properties"))
	if err != nil || !strings.Contains(string(properties), fmt.Sprintf("server-port=%d\n", want)) {
		t.Fatalf("configured server port differs from join address: %v, %s", err, properties)
	}
	for _, setting := range []string{
		"online-mode=true\n", "difficulty=hard\n", "max-players=10\n", "pvp=false\n",
		fmt.Sprintf("white-list=%t\n", !anyone),
		fmt.Sprintf("enforce-whitelist=%t\n", !anyone),
	} {
		if !strings.Contains(string(properties), setting) {
			t.Fatalf("missing %q in server.properties", setting)
		}
	}
	if anyone {
		if _, err := os.Stat(filepath.Join(world, "whitelist.json")); !os.IsNotExist(err) {
			t.Fatalf("unexpected whitelist setup: %v", err)
		}
	}
	eventually(t, func() bool { _, err := os.Stat(filepath.Join(world, "saved-fixture")); return err == nil })
	if err := h.Stop(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := h.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if h.Status().State != "stopped" || h.Status().Address != "" {
		t.Fatal(h.Status())
	}
	if data, e := os.ReadFile(filepath.Join(world, "commands")); e != nil || !strings.Contains(string(data), "gamerule minecraft:pvp false\n") {
		t.Fatalf("commands: %s %v", data, e)
	}
	commands, _ := os.ReadFile(filepath.Join(world, "commands"))
	count := strings.Count(string(commands), "whitelist add ")
	if anyone && count != 0 || !anyone && (count != 2 || !strings.Contains(string(commands), "whitelist add Robin\n")) {
		t.Fatalf("unexpected approval commands: %s", commands)
	}
	if _, err := os.Stat(filepath.Join(world, "stopped-fixture")); err != nil {
		t.Fatal(err)
	}
}

func TestCancelDuringPreparation(t *testing.T) {
	h := New()
	h.prepare = func(ctx context.Context, _ string, _ Pack) error { <-ctx.Done(); return ctx.Err() }
	if err := h.Start(launchOptions(t.TempDir())); err != nil {
		t.Fatal(err)
	}
	if err := h.Stop(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := h.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if h.Status().State != "stopped" {
		t.Fatal(h.Status())
	}
}

func TestCatalogJavaCoverage(t *testing.T) {
	for _, r := range Releases {
		a, ok := javaArchives[r.Java]
		if !ok || !strings.HasPrefix(a.url, fmt.Sprintf("https://github.com/adoptium/temurin%d-binaries/releases/download/", r.Java)) || len(a.sha) != 64 || a.size <= 0 {
			t.Fatal("no pinned Java for", r.Version, r.Java)
		}
	}
	opts := launchOptions(t.TempDir())
	opts.Java = "java.exe"
	if New().Start(opts) == nil {
		t.Fatal("relative executable path accepted")
	}
}

// Both paths must reach the worker before attempting any Java/network I/O.
// Stop before the pack stage so the test does not download or run game code.
func TestAutomaticJavaHostAndTrial(t *testing.T) {
	for _, p := range []Pack{Vanilla("1.20.1"), Vanilla("1.21.4"), Vanilla("26.4.1"), Presets()[0], Presets()[1]} {
		t.Run(p.Game+"-"+p.Name, func(t *testing.T) {
			root := t.TempDir()
			w, e := Create(root, "Fixture", p)
			if e != nil {
				t.Fatal(e)
			}
			if e = os.Mkdir(filepath.Join(w.directory(root), "world"), 0700); e != nil {
				t.Fatal(e)
			}
			if e = writeText(filepath.Join(w.directory(root), "world"), "level.dat", "fixture"); e != nil {
				t.Fatal(e)
			}
			worlds, e := Library(root)
			if e != nil || len(worlds) != 1 {
				t.Fatal("saved world not found", e)
			}
			trial, e := CreateTrial(root, worlds[0], p)
			if e != nil {
				t.Fatal(e)
			}
			trial.Players = []string{"Alex"}
			for _, testTrial := range []bool{false, true} {
				h := New()
				want, _ := FindRelease(p.Game)
				h.resolveJava = func(ctx context.Context, home string, r Release, phase func(string)) (string, error) {
					if home != root || r != want {
						t.Errorf("unexpected runtime selection %s %v", home, r)
					}
					phase("Testing automatic setup")
					<-ctx.Done()
					return "", ctx.Err()
				}
				if testTrial {
					e = h.StartTrial(root, trial, "", 25565)
				} else {
					opts := launchOptions(root)
					opts.Java = ""
					opts.World = worlds[0]
					e = h.Start(opts)
				}
				if e != nil {
					t.Fatal(e)
				}
				eventually(t, func() bool { return h.Status().Message == "Testing automatic setup" })
				if e = h.Stop(); e != nil {
					t.Fatal(e)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				e = h.Wait(ctx)
				cancel()
				if e != nil || h.Status().State != "stopped" {
					t.Fatal("Java cancellation failed", e, h.Status())
				}
			}
		})
	}
}

func TestWorldCanShare(t *testing.T) {
	root := t.TempDir()
	w := World{ID: "123456789abcdef0", Players: []string{"Alex"}}
	dir := w.directory(root)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	props := "online-mode=true\nwhite-list=true\nenforce-whitelist=true\nenable-rcon=false\nenable-query=false\n"
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("server.properties", props)
	if w.CanShare(root) {
		t.Fatal("missing whitelist")
	}
	write("whitelist.json", `[{"name":"Alex","uuid":"11111111-1111-1111-1111-111111111111"}]`)
	if !w.CanShare(root) {
		t.Fatal("restricted world unavailable")
	}
	open := w
	open.Anyone = true
	open.Players = nil
	if open.CanShare(root) {
		t.Fatal("restricted world labeled open")
	}
	unrestricted := strings.NewReplacer("white-list=true", "white-list=false", "enforce-whitelist=true", "enforce-whitelist=false").Replace(props)
	write("server.properties", unrestricted)
	if !open.CanShare(root) || w.CanShare(root) {
		t.Fatal("wrong access mode")
	}
	write("server.properties", strings.Replace(unrestricted, "online-mode=true", "online-mode=false", 1))
	if open.CanShare(root) {
		t.Fatal("open world without Java authentication")
	}
	for _, bad := range []string{"", props + "white-list=false\n", strings.Replace(props, "online-mode=true", "online-mode=false", 1), strings.Replace(props, "enable-rcon=false", "enable-rcon=true", 1)} {
		write("server.properties", bad)
		if w.CanShare(root) {
			t.Fatal("accepted invalid settings", bad)
		}
	}
}
