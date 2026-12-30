package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModCacheSafety(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	jar := fabricJar(t, "demo", "26.3")
	item := sourceItem{source: "modrinth", project: "Project1", release: "Release1", file: "demo.jar",
		link: "https://cdn.modrinth.com/data/Project1/versions/Release1/demo.jar", size: int64(len(jar)),
		sha1: fmt.Sprintf("%x", sha1.Sum(jar)), sha512: fmt.Sprintf("%x", sha512.Sum512(jar))}
	folder := filepath.Join(home, modCacheFolder)
	cache := filepath.Join(folder, item.cacheName())
	part := filepath.Join(folder, strings.Repeat("a", 64)+".part")
	other := filepath.Join(folder, "unrelated.jar")
	putPrism(t, part, []byte("interrupted"))
	putPrism(t, other, []byte("leave me"))
	rememberMod(ctx, home, item, jar)
	if data, _ := cachedMod(ctx, home, item); !bytes.Equal(data, jar) {
		t.Fatal("no verified cache entry")
	}
	if _, err := os.Lstat(part); !os.IsNotExist(err) {
		t.Fatal("unfinished transfer remains", err)
	}
	if data, err := os.ReadFile(other); err != nil || string(data) != "leave me" {
		t.Fatal("unrelated file changed")
	}
	manual := item
	manual.link = ""
	if _, _, err := (sourceClient{}).verifiedMod(ctx, home, manual); err == nil {
		t.Fatal("cache bypassed a manual download")
	}
	putPrism(t, cache, []byte("short"))
	if data, _ := cachedMod(ctx, home, item); data != nil {
		t.Fatal("accepted a truncated entry")
	}
	rememberMod(ctx, home, item, jar)
	external := filepath.Join(home, "external.jar")
	if err := os.Link(cache, external); err != nil {
		t.Fatal(err)
	}
	if data, _ := cachedMod(ctx, home, item); data != nil {
		t.Fatal("accepted a hard link")
	}
	rememberMod(ctx, home, item, jar)
	first, err := os.Stat(cache)
	last, otherErr := os.Stat(external)
	if err != nil || otherErr != nil || !os.SameFile(first, last) {
		t.Fatal("cache replaced a hard link")
	}
}
