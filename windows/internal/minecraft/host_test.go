package minecraft

import (
	"bufio"
	"context"
	"crypto/sha256"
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
	for scanner.Scan() {
		switch scanner.Text() {
		case "whitelist add Alex":
			_ = os.WriteFile("whitelist.json", []byte(`[{"name":"Alex","uuid":"01234567-1234-1234-1234-123456789abc"}]`), 0600)
		case "save-all flush":
			_ = os.WriteFile("saved-fixture", []byte("flush requested"), 0600)
		case "stop":
			_ = os.WriteFile("stopped-fixture", []byte("stop requested"), 0600)
			os.Exit(0)
		}
	}
	os.Exit(1)
}

func launchOptions(dir string) Launch {
	return Launch{World: World{ID: oldID, Name: "Test", Pack: Vanilla(Version)}, DataDirectory: dir, Java: "fixture.exe", Address: "192.168.50.12", Name: "Harbor", Port: 25565, Players: []string{"Alex"}}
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
	dir := t.TempDir()
	h := New()
	h.prepare = func(context.Context, string, Pack) error { return nil }
	h.checkPort = func(netip.Addr, int) error { return nil }
	h.command = func(_ string, _ ...string) *exec.Cmd {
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
	if err := h.Start(opts); err != nil {
		t.Fatal(err)
	}
	if err := h.Start(opts); err == nil {
		t.Fatal("allowed a second server")
	}
	eventually(t, func() bool { return h.Status().State == "running" })
	if h.Status().Address != "192.168.50.12:25565" {
		t.Fatal(h.Status())
	}
	if err := h.Save(); err != nil {
		t.Fatal(err)
	}
	world := filepath.Join(dir, "minecraft-"+Version)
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
