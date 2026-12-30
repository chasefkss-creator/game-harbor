package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Never mix replaceable downloads with the mod-cache that backs exported packs.
const (
	modCacheFolder = "mod-downloads"
	modCacheFiles  = 256
	modCacheBytes  = 512 << 20
)

var (
	modCacheMu    sync.Mutex
	modCacheEntry = regexp.MustCompile("^[0-9a-f]{64}[.](jar|part)$")
)

func (i sourceItem) cacheName() string {
	id := strings.Join([]string{i.source, i.project, i.release, i.sha1, i.sha512}, "/")
	return fmt.Sprintf("%x.jar", sha256.Sum256([]byte(id)))
}

func (i sourceItem) matches(meta sourceMeta) bool {
	return meta.sha1 == i.sha1 && (i.sha512 == "" || meta.sha512 == i.sha512)
}

// Return only complete files that still match every reviewed checksum. A miss
// (including an inaccessible cache) goes through the normal provider transfer.
func cachedMod(ctx context.Context, home string, i sourceItem) ([]byte, sourceMeta) {
	base, err := openPrismDir(home)
	if err != nil {
		return nil, sourceMeta{}
	}
	defer base.Close()
	folder, err := openPrismChild(base, modCacheFolder)
	if err != nil {
		return nil, sourceMeta{}
	}
	defer folder.Close()
	file, size, token, err := openPrismToken(folder, i.cacheName(), i.size)
	if err != nil {
		return nil, sourceMeta{}
	}
	defer file.Close()
	if size != i.size {
		return nil, sourceMeta{}
	}
	data := make([]byte, size)
	if _, err = io.ReadFull(prismReader{ctx, file}, data); err != nil {
		return nil, sourceMeta{}
	}
	if after, err := prismToken(file, i.cacheName()); err != nil || after != token {
		return nil, sourceMeta{}
	}
	meta, err := readSourceJar(bytes.NewReader(data), size, i.loader)
	if err != nil || !i.matches(meta) {
		return nil, sourceMeta{}
	}
	return data, meta
}

// Only evict our own single-link files, oldest first. Ignore unrelated entries.
func makeModCacheRoom(folder *os.Root, name string, size int64) bool {
	dir, err := folder.Open(".")
	if err != nil {
		return false
	}
	defer dir.Close()
	entries, err := dir.ReadDir(2*modCacheFiles + 1)
	if (err != nil && err != io.EOF) || len(entries) > 2*modCacheFiles {
		return false
	}
	var files []os.FileInfo
	for _, entry := range entries {
		n := entry.Name()
		if !modCacheEntry.MatchString(n) {
			continue
		}
		info, err := folder.Lstat(n)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		if n == name || strings.HasSuffix(n, ".part") {
			if !removeModCacheFile(folder, n) {
				return false
			}
			continue
		}
		files = append(files, info)
		size += info.Size()
	}
	slices.SortFunc(files, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for len(files) >= modCacheFiles || size > modCacheBytes {
		if len(files) == 0 || !removeModCacheFile(folder, files[0].Name()) {
			return false
		}
		size -= files[0].Size()
		files = files[1:]
	}
	return true
}

func removeModCacheFile(folder *os.Root, name string) bool {
	file, _, _, err := openPrismToken(folder, name, modCacheBytes)
	if err != nil {
		return false
	}
	return file.Close() == nil && folder.Remove(name) == nil
}

// This cache is optional. Never let a cache write fail an approved copy.
func rememberMod(ctx context.Context, home string, i sourceItem, data []byte) {
	if ctx.Err() != nil || home == "" || i.size > modCacheBytes || !modCacheMu.TryLock() {
		return
	}
	defer modCacheMu.Unlock()
	if err := os.Mkdir(home, 0700); err != nil && !os.IsExist(err) {
		return
	}
	base, err := openPrismDir(home)
	if err != nil {
		return
	}
	defer base.Close()
	if free, err := prismFree(home); err != nil || free < uint64(i.size)+maxSourceTotal+prismReserve {
		return
	}
	if err = base.Mkdir(modCacheFolder, 0700); err != nil && !os.IsExist(err) {
		return
	}
	folder, err := openPrismChild(base, modCacheFolder)
	if err != nil {
		return
	}
	defer folder.Close()
	name := i.cacheName()
	if !makeModCacheRoom(folder, name, i.size) {
		return
	}
	part := fmt.Sprintf("%x.part", sha256.Sum256([]byte(rand.Text())))
	if err = writePrismBytes(ctx, folder, part, data); err != nil || ctx.Err() != nil || folder.Rename(part, name) != nil {
		removeModCacheFile(folder, part)
	}
}
