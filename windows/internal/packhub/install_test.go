package packhub

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func installContents(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Exercise the same review/install boundary as the dashboard, including
// re-resolving a provider's mutable metadata against a fixed local archive.
func TestInstallReviewedPack(t *testing.T) {
	const remote = "edge.forgecdn.net/files/31/005/Extra.jar"
	const metadata = "api.curseforge.com/v1/mods/30/files/31005"
	release := func(id, project int, name, content string) string {
		return fmt.Sprintf(`{"data":{"id":%d,"gameId":432,"modId":%d,"fileName":"%s","fileLength":%d,"fileStatus":4,"isAvailable":true,"downloadUrl":"https://edge.forgecdn.net/files/%d/%03d/%s","hashes":[{"algo":1,"value":"%x"}]}}`, id, project, name, len(content), id/1000, id%1000, name, sha1.Sum([]byte(content)))
	}
	replies := map[string]string{
		"api.curseforge.com/v1/mods/20":             `{"data":{"id":20,"gameId":432,"classId":6,"status":4,"slug":"manual","isAvailable":true,"allowModDistribution":false}}`,
		"api.curseforge.com/v1/mods/20/files/21004": release(21004, 20, "Manual.jar", "mine"),
		"api.curseforge.com/v1/mods/30":             `{"data":{"id":30,"gameId":432,"classId":6,"status":4,"slug":"extra","isAvailable":true,"allowModDistribution":true}}`,
		metadata:                                    release(31005, 30, "Extra.jar", "pack"),
	}
	c := clientFixture(t, replies)
	raw := clientArchiveFixture(t, map[string]string{
		"manifest.json":                  `{"manifestType":"minecraftModpack","manifestVersion":1,"minecraft":{"version":"1.20.1","modLoaders":[{"id":"forge-47.2.0","primary":true}]},"files":[{"projectID":20,"fileID":21004,"required":true},{"projectID":30,"fileID":31005,"required":false}]}`,
		"overrides/config/graphics.toml": "dark",
	})
	archive := filepath.Join(c.Downloads, "Pack.zip")
	if err := os.WriteFile(archive, raw, 0600); err != nil {
		t.Fatal(err)
	}
	id, version := localFixture(t, Local(c))
	q := Request{Op: "review", Source: "local", Project: id, Version: version, Target: "Friends", Confirm: true}
	host := Host{Instances: t.TempDir(), Check: func() error { return nil }}
	world := filepath.Join(host.Instances, q.Target, "minecraft", "saves", "Keep", "level.dat")
	if err := os.MkdirAll(filepath.Dir(world), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(world, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}

	result, err := c.Do(t.Context(), q, host)
	if err != nil {
		t.Fatal(err)
	}
	review := result.(map[string]any)["review"].(Review)
	if review.Files != 3 || len(review.Token) != 64 || len(review.Manual) != 1 ||
		!strings.Contains(review.Manual[0], "https://www.curseforge.com/minecraft/mc-mods/manual/files/21004") ||
		!slices.Equal(review.Optional, []string{"mods/Extra.jar"}) {
		t.Fatal(review)
	}
	q.Op, q.Token = "install", review.Token
	refused := func(reason string) {
		t.Helper()
		if _, err := c.Do(t.Context(), q, host); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("expected %q, got %v", reason, err)
		}
		entries, err := os.ReadDir(host.Instances)
		if err != nil || len(entries) != 1 || entries[0].Name() != "Friends" || installContents(t, world) != "original" {
			t.Fatalf("installation changed the library: %v %v", entries, err)
		}
	}

	q.Confirm = false
	refused("Confirm")
	q.Confirm = true
	replies[metadata] = release(31005, 30, "Extra.jar", "edit")
	refused("release changed")
	replies[metadata] = release(31005, 30, "Extra.jar", "pack")
	refused("Save Manual.jar")
	manual := filepath.Join(c.Downloads, "Manual.jar")
	if err := os.WriteFile(manual, []byte("fake"), 0600); err != nil {
		t.Fatal(err)
	}
	refused("verify Manual.jar")
	if err := os.WriteFile(manual, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	q.Options = "1"
	replies[remote] = "fake"
	refused("verify Extra.jar")
	delete(replies, remote) // Any request for an unchecked optional file fails this test.

	for _, optional := range []bool{false, true} {
		q.Options = "0"
		if optional {
			q.Options = "1"
		}
		if optional {
			replies[remote] = "pack"
		}
		progress := 0
		host.Progress = func(done, total int) {
			if done != progress+1 || total != 2 && !optional || total != 3 && optional {
				t.Errorf("bad progress %d/%d", done, total)
			}
			progress = done
		}
		got, err := c.Do(t.Context(), q, host)
		if err != nil {
			t.Fatal(err)
		}
		created := got.(map[string]string)["instance"]
		if !strings.HasPrefix(created, "Harbor-") || progress < 2 {
			t.Fatal(created, progress)
		}
		root := filepath.Join(host.Instances, created)
		if !strings.Contains(installContents(t, filepath.Join(root, "instance.cfg")), "\nname=Friends\n") {
			t.Fatal("missing profile marker")
		}
		var manifest struct {
			Components []struct{ UID, Version string }
		}
		if json.Unmarshal([]byte(installContents(t, filepath.Join(root, "mmc-pack.json"))), &manifest) != nil ||
			len(manifest.Components) != 2 || manifest.Components[0].UID != "net.minecraft" || manifest.Components[0].Version != "1.20.1" ||
			manifest.Components[1].UID != "net.minecraftforge" || manifest.Components[1].Version != "47.2.0" {
			t.Fatal(manifest)
		}
		game := filepath.Join(root, "minecraft")
		if installContents(t, filepath.Join(game, "mods", "Manual.jar")) != "mine" || installContents(t, filepath.Join(game, "config", "graphics.toml")) != "dark" {
			t.Fatal("wrong game contents")
		}
		extra := filepath.Join(game, "mods", "Extra.jar")
		if optional {
			if installContents(t, extra) != "pack" {
				t.Fatal("corrupt optional mod")
			}
		} else if _, err := os.Stat(extra); !os.IsNotExist(err) {
			t.Fatal("unexpected optional mod", err)
		}
	}
	if entries, err := os.ReadDir(host.Instances); err != nil || len(entries) != 3 || installContents(t, world) != "original" ||
		installContents(t, archive) != string(raw) || installContents(t, manual) != "mine" {
		t.Fatal("original or download changed", entries, err)
	}
}

func TestInstallPublication(t *testing.T) {
	for _, mode := range []string{"publish", "busy", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := Plan{Game: "1.21", Loader: "vanilla", Files: []File{{Path: "options.txt", Data: []byte("settings")}}}
			busy := errors.New("Prism opened during install")
			checkedPending := false
			check := func() error {
				entries, err := os.ReadDir(root)
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) == 0 {
					return nil
				}
				staged := filepath.Join(root, entries[0].Name())
				if _, err := os.Lstat(filepath.Join(staged, "instance.cfg")); !os.IsNotExist(err) {
					t.Fatal("published before final check", err)
				}
				if installContents(t, filepath.Join(staged, "minecraft", "options.txt")) != "settings" ||
					!strings.Contains(installContents(t, filepath.Join(staged, "harbor.pending")), "name=New") {
					t.Fatal("incomplete staging")
				}
				checkedPending = true
				if mode == "busy" {
					return busy
				}
				return nil
			}
			progress := func(done, total int) {
				if mode == "cancel" {
					cancel()
				}
			}
			id, err := (Client{}).install(ctx, p, Request{Target: "New"}, root, check, progress)
			if mode == "publish" {
				if err != nil || !checkedPending {
					t.Fatal("missed publication guard", id, err)
				}
				if _, err := os.Stat(filepath.Join(root, id, "harbor.pending")); !os.IsNotExist(err) {
					t.Fatal("pending marker survived", err)
				}
				if !strings.Contains(installContents(t, filepath.Join(root, id, "instance.cfg")), "name=New") {
					t.Fatal("missing profile")
				}
				return
			}
			if mode == "busy" && (!checkedPending || !errors.Is(err, busy)) || mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(mode, err)
			}
			if rows, e := os.ReadDir(root); e != nil || len(rows) != 0 || id != "" {
				t.Fatal("failed installation left files", rows, e)
			}
		})
	}
}

func TestInstallPathBoundaries(t *testing.T) {
	for _, name := range []string{"../instance.cfg", "/mods/test.jar", `mods\x.jar`, "mods/../config/game.ini", "mods/x.jar:stream", "mods/COM1.jar", "config/bad.", "mods/run.CMD", "saves/world/level.dat", "instance.cfg", "MODS/A.jar", "mods/a.jar/child"} {
		p := Plan{Game: "1.20", Loader: "vanilla", Files: []File{{Path: "mods/a.jar", Data: []byte("a")}, {Path: name, Data: []byte("b")}}}
		if _, err := assess("local", "pack", "release", p); err == nil {
			t.Errorf("accepted path %q", name)
		}
	}
	dir := t.TempDir()
	original := filepath.Join(dir, "original.jar")
	if err := os.WriteFile(original, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(original, filepath.Join(dir, "manual.jar")); err != nil {
		t.Skip("symlinks unavailable")
	}
	if file, e := readLocal(dir, "manual.jar"); e == nil {
		file.Close()
		t.Fatal("followed linked manual file")
	}
	link := filepath.Join(t.TempDir(), "instances")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("directory symlinks unavailable")
	}
	if _, err := (Client{}).install(t.Context(), Plan{}, Request{Target: "New"}, link, func() error { return nil }, nil); err == nil {
		t.Fatal("followed linked instances folder")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 || installContents(t, original) != "preserve" {
		t.Fatal("changed linked folder", entries, err)
	}
}

func TestKeepReplacementDirectory(t *testing.T) {
	root := t.TempDir()
	moved := filepath.Join(root, "moved")
	marker := ""
	checks := 0
	check := func() error {
		checks++
		if checks == 2 {
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 1 {
				t.Fatal(err, entries)
			}
			staging := filepath.Join(root, entries[0].Name())
			if err = os.Rename(staging, moved); err != nil {
				t.Skip("open directory cannot be renamed here")
			}
			if err = os.Mkdir(staging, 0700); err != nil {
				t.Fatal(err)
			}
			marker = filepath.Join(staging, "original")
			if err = os.WriteFile(marker, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	_, err := (Client{}).install(t.Context(), Plan{Game: "1.20", Loader: "vanilla"}, Request{Target: "Test"}, root, check, nil)
	if err == nil || installContents(t, marker) != "keep" {
		t.Fatal("replaced staging folder")
	}
	if _, err := os.Stat(filepath.Join(moved, "instance.cfg")); !os.IsNotExist(err) {
		t.Fatal("published moved profile")
	}
}

// A new PC opens an invite link before Prism has ever run. The pack must not
// download again, and the reason must not blame free space.
func TestInstallNeedsPrismFolder(t *testing.T) {
	c := clientFixture(t, nil) // Any provider request fails this test.
	missing := filepath.Join(t.TempDir(), "PrismLauncher", "instances")
	q := Request{Op: "install", Source: "technic", Project: "tekkit-2", Version: "1.2.6", Token: strings.Repeat("a", 64), Target: "Tekkit 2 1.2.6", Confirm: true}
	host := Host{Instances: missing, Check: func() error { return nil }, Free: func(string) (uint64, error) {
		t.Error("checked free space in a missing folder")
		return 0, os.ErrNotExist
	}}
	for _, reuse := range []bool{false, true} {
		q.Reuse = reuse
		if _, err := c.Do(t.Context(), q, host); !errors.Is(err, errNoPrism) {
			t.Fatalf("expected Prism setup advice, got %v", err)
		}
	}
	if _, err := os.Stat(filepath.Dir(missing)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a Prism folder", err)
	}
}
