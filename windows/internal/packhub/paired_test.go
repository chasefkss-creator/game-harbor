package packhub

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPairedForgeRepository(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.MkdirAll("minecraft/mods/memory_repo/example", 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := root.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("harbor.technic", "tekkit-2@1.2.6")
	write("mmc-pack.json", `{"formatVersion":1,"components":[{"uid":"net.minecraft","version":"1.12.2"},{"uid":"net.minecraftforge","version":"14.23.5.2860"}]}`)
	write("minecraft/mods/mod.jar", "original")
	token := strings.Repeat("a", 64)
	clean, err := pairedFingerprint(t.Context(), root, token)
	if err != nil {
		t.Fatal(err)
	}
	const jar = "minecraft/mods/memory_repo/example/mod.jar"
	write(jar, "nested")
	write(jar+".meta", "manifest")
	// Check the exact format used to pin the real first-launch trees without
	// distributing third-party binaries in the test suite.
	want := sha256.Sum256([]byte("\"harbor.technic\" 14\ntekkit-2@1.2.6" +
		"\"minecraft/mods/memory_repo/example/mod.jar\" 6\nnested" +
		"\"minecraft/mods/memory_repo/example/mod.jar.meta\" 8\nmanifest"))
	base, repo, err := pairedDigests(t.Context(), root, token)
	if err != nil || base != clean || repo != fmt.Sprintf("%x", want) {
		t.Fatalf("unexpected receipt or repository digest: %s %s %v", base, repo, err)
	}
	if _, err := pairedFingerprint(t.Context(), root, token); err == nil {
		t.Fatal("accepted unrecognized nested JAR and metadata")
	}
	write("minecraft/mods/mod.jar", "modified")
	base, after, err := pairedDigests(t.Context(), root, token)
	if err != nil || base == clean || after != repo {
		t.Fatal("ordinary mod change was not isolated to the receipt", err)
	}
	write("harbor.technic", "hexxit-ii@1.6.1")
	_, after, err = pairedDigests(t.Context(), root, token)
	if err != nil || after == repo {
		t.Fatal("repository was not bound to its release", err)
	}
}

func TestPairedClientReuseRequiresUnchangedMods(t *testing.T) {
	dir := t.TempDir()
	p := Plan{Name: "Tekkit 2", Game: "1.12.2", Loader: "forge", LoaderVersion: "14.23.5.2860", Files: []File{{Path: "mods/mod.jar", Data: []byte("fixture")}}}
	q := Request{Source: "technic", Project: "tekkit-2", Version: "1.2.6", Token: strings.Repeat("a", 64), Target: "Tekkit 2"}
	id, e := (Client{}).install(t.Context(), p, q, dir, func() error { return nil }, nil)
	if e != nil {
		t.Fatal(e)
	}
	if reusableClient(t.Context(), dir, q.Token) != id || reusableClient(t.Context(), dir, strings.Repeat("b", 64)) != "" {
		t.Fatal("release mismatch")
	}
	profile := filepath.Join(dir, id, "mmc-pack.json")
	const cached = `{"formatVersion":1,"components":[{"uid":"org.lwjgl","version":"2.9.4-nightly-20150209","dependencyOnly":true},{"uid":"net.minecraft","version":"1.12.2","cachedName":"Minecraft"},{"uid":"net.minecraftforge","version":"14.23.5.2860"}]}`
	for _, bad := range []string{strings.Replace(cached, "2860", "2859", 1), strings.Replace(cached, "cachedName", "disabled", 1)} {
		if err := os.WriteFile(profile, []byte(bad), 0600); err != nil || reusableClient(t.Context(), dir, q.Token) != "" {
			t.Fatal("changed components", err)
		}
	}
	if err := os.WriteFile(profile, []byte(cached), 0600); err != nil || reusableClient(t.Context(), dir, q.Token) != id {
		t.Fatal("Prism cache", err)
	}
	for _, name := range []string{"extra.jar", "mod.jar"} {
		file := filepath.Join(dir, id, "minecraft", "mods", name)
		if e := os.WriteFile(file, []byte("changed"), 0600); e != nil {
			t.Fatal(e)
		}
		if reusableClient(t.Context(), dir, q.Token) != "" {
			t.Fatal("reused modified client", name)
		}
		if e := os.Remove(file); e != nil {
			t.Fatal(e)
		}
	}
}
