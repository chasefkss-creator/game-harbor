package packhub

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

const maxFile = 256 << 20
const maxTotal = 2 << 30

var gameVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.+-]{0,79}$`)
var label = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._()+!-]{0,69}$`)
var uids = map[string]string{"forge": "net.minecraftforge", "neoforge": "net.neoforged", "quilt": "org.quiltmc.quilt-loader", "fabric": "net.fabricmc.fabric-loader", "vanilla": ""}
var fileHosts = []string{"cdn.modrinth.com", "edge.forgecdn.net", "mediafilez.forgecdn.net", "media.forgecdn.net", "dist.modpacks.ch", "cdn.atlauncher.com", "download.nodecdn.net", "mirror-mods.technicpack.net", "solder.technicpack.net"}

type Review struct {
	Groups, Choices                          []string
	Name, Game, Loader, LoaderVersion, Token string
	Files                                    int
	Size                                     int64
	Unknown                                  int
	Optional, Manual, Warnings, Paths        []string
}

func checksum(value string) hash.Hash {
	switch len(value) {
	case 128:
		return sha512.New()
	case 64:
		return sha256.New()
	case 40:
		return sha1.New()
	case 32:
		return md5.New()
	}
	return nil
}
func assess(source, project, version string, p Plan) (Review, error) {
	r := Review{Name: p.Name, Game: p.Game, Loader: p.Loader, LoaderVersion: p.LoaderVersion, Warnings: p.Warnings}
	if _, ok := uids[p.Loader]; !ok || !gameVersion.MatchString(p.Game) || (p.Loader != "vanilla" && !gameVersion.MatchString(p.LoaderVersion)) {
		return r, errors.New("This release needs a supported Minecraft and loader version.")
	}
	if len(p.Files) > 4096 {
		return r, errors.New("Choose a pack with at most 4,096 files.")
	}
	slices.SortFunc(p.Files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	sum := sha256.New()
	enc := json.NewEncoder(sum)
	enc.Encode([]string{source, project, version, p.Name, p.Game, p.Loader, p.LoaderVersion, p.ManagedType, p.ManagedID, p.ManagedVersion, p.ReleaseDigest})
	enc.Encode(p.Warnings)
	seen := map[string]bool{}
	inline := 0
	for _, f := range p.Files {
		k := strings.ToLower(f.Path)
		if !allowFile(f.Path) || seen[k] {
			return r, fmt.Errorf("Duplicate or unsupported game file %q.", f.Path)
		}
		seen[k] = true
		if f.Size < 0 || f.Size > maxFile || len(f.Data) > maxFile {
			return r, errors.New("One of the files exceeds 256 MiB.")
		}
		size := f.Size
		if f.Data != nil {
			inline += len(f.Data)
			if inline > 256<<20 || f.URL != "" || f.Manual != "" {
				return r, errors.New("Invalid or oversized bundled content.")
			}
			size = int64(len(f.Data))
		} else {
			if _, err := hex.DecodeString(f.Hash); err != nil || checksum(f.Hash) == nil {
				return r, fmt.Errorf("No usable published checksum for %s.", path.Base(f.Path))
			}
			if f.Manual != "" {
				if f.URL != "" || !strings.HasPrefix(f.Manual, "https://") {
					return r, errors.New("Invalid manual download.")
				}
				r.Manual = append(r.Manual, f.Path+" — "+f.Manual)
			} else if !permitted(f.URL, fileHosts...) {
				return r, fmt.Errorf("Unsupported download source for %s.", path.Base(f.Path))
			}
			if size == 0 {
				r.Unknown++
			}
		}
		if f.Optional {
			r.Optional = append(r.Optional, f.Path)
			r.Groups = append(r.Groups, f.Group)
			r.Choices = append(r.Choices, f.Choice)
		}
		r.Paths = append(r.Paths, f.Path)
		r.Size += size
		if r.Size > maxTotal {
			return r, errors.New("This pack exceeds the 2 GiB limit.")
		}
		r.Files++
		data := sha256.Sum256(f.Data)
		f.Data = nil
		enc.Encode(f)
		enc.Encode(data)
	}
	for k := range seen {
		for dir := path.Dir(k); dir != "."; dir = path.Dir(dir) {
			if seen[dir] {
				return r, errors.New("The pack uses a file as a directory. Choose a different release.")
			}
		}
	}
	r.Token = hex.EncodeToString(sum.Sum(nil))
	return r, nil
}
func readLocal(dir, name string) (*os.File, error) {
	root, err := checkedRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFile {
		return nil, errors.New("Unavailable download.")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(info, after) {
		f.Close()
		return nil, errors.New("Download changed.")
	}
	return f, nil
}
func (c Client) copyFile(ctx context.Context, dst *os.Root, f File, total *atomic.Int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dest := filepath.FromSlash("minecraft/" + f.Path)
	if err := dst.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	out, err := dst.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	var n int64
	if f.Data != nil {
		n = int64(len(f.Data))
		if _, err := out.Write(f.Data); err != nil {
			return err
		}
	} else {
		var in io.ReadCloser
		if f.Manual != "" {
			in, err = readLocal(c.Downloads, path.Base(f.Path))
			if err != nil {
				return fmt.Errorf("Save %s in Downloads from the listed author page, then retry.", path.Base(f.Path))
			}
		} else {
			in, err = c.stream(ctx, f.URL, false, fileHosts...)
			if err != nil {
				return fmt.Errorf("%s — %w", path.Base(f.Path), err)
			}
		}
		defer in.Close()
		limit := int64(maxFile)
		if f.Size > 0 {
			limit = f.Size
		}
		sum := checksum(f.Hash)
		var buf bytes.Buffer
		var w io.Writer = out
		if f.TechnicEntry != "" {
			w = &buf
		}
		n, err = io.Copy(io.MultiWriter(w, sum), io.LimitReader(in, limit+1))
		if err != nil {
			return fmt.Errorf("Could not finish writing %s. Check the connection and free space, then retry.", path.Base(f.Path))
		}
		if n > limit || n == 0 || (f.Size > 0 && n != f.Size) || !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), f.Hash) {
			return fmt.Errorf("Could not verify %s. Nothing was installed.", path.Base(f.Path))
		}
		if f.TechnicEntry != "" {
			data, err := technicEntry(buf.Bytes(), f.TechnicEntry)
			if err != nil {
				return err
			}
			if len(data) > maxFile {
				return errors.New("Expanded mod is too large.")
			}
			n = int64(len(data))
			if _, err := out.Write(data); err != nil {
				return err
			}
		}
	}
	if total.Add(n) > maxTotal {
		return errors.New("The installed files exceed 2 GiB.")
	}
	return out.Close()
}

func (c Client) populate(ctx context.Context, dst *os.Root, files []File, progress func(int, int), total *atomic.Int64) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	next, done := 0, 0
	for range min(4, len(files)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				if next == len(files) || ctx.Err() != nil {
					mu.Unlock()
					return
				}
				f := files[next]
				next++
				mu.Unlock()
				err := c.copyFile(ctx, dst, f, total)
				mu.Lock()
				if err != nil {
					if first == nil {
						first = err
						cancel()
					}
					mu.Unlock()
					return
				}
				done++
				if progress != nil {
					progress(done, len(files))
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if first != nil {
		return first
	}
	return ctx.Err()
}

func newMetadata(dst *os.Root, name string, data []byte) error {
	f, e := dst.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if _, e = f.Write(data); e != nil {
		f.Close()
		return e
	}
	return f.Close()
}
func (c Client) install(ctx context.Context, p Plan, q Request, rootPath string, check func() error, progress func(int, int)) (string, error) {
	if !label.MatchString(q.Target) || strings.TrimSpace(q.Target) != q.Target {
		return "", errors.New("Choose a profile name of 1–70 letters, digits, spaces or simple punctuation.")
	}
	if err := check(); err != nil {
		return "", err
	}
	root, err := checkedRoot(rootPath)
	if err != nil {
		return "", errors.New("Open Prism once to create your local instances folder.")
	}
	defer root.Close()
	original, err := root.Stat(".")
	if err != nil {
		return "", err
	}
	id := "Harbor-" + rand.Text()
	if err := root.Mkdir(id, 0700); err != nil {
		return "", err
	}
	staged, err := root.Lstat(id)
	if err != nil || !staged.IsDir() {
		return "", errors.New("Could not create the profile safely.")
	}
	sameStage := func() bool {
		info, e := root.Lstat(id)
		return e == nil && info.IsDir() && os.SameFile(staged, info)
	}
	published := false
	defer func() {
		if !published && sameStage() {
			root.RemoveAll(id)
		}
	}()
	dst, err := root.OpenRoot(id)
	if err != nil {
		return "", err
	}
	defer dst.Close()
	if st, e := dst.Stat("."); e != nil || !os.SameFile(st, staged) {
		return "", errors.New("The new profile moved.")
	}
	if err = dst.MkdirAll(filepath.Join("minecraft", "mods"), 0700); err != nil {
		return "", err
	}
	var files, manual []File
	i := 0
	for _, f := range p.Files {
		if f.Optional {
			i++
			if i > len(q.Options) || q.Options[i-1] != '1' {
				continue
			}
		}
		if f.Manual != "" {
			manual = append(manual, f)
		} else {
			files = append(files, f)
		}
	}
	// Validate author-supplied files before starting the network batch.
	var total atomic.Int64
	for j, f := range manual {
		if err := c.copyFile(ctx, dst, f, &total); err != nil {
			return "", err
		}
		if progress != nil {
			progress(j+1, len(manual)+len(files))
		}
	}
	notify := func(n, count int) {
		if progress != nil {
			progress(n+len(manual), count+len(manual))
		}
	}
	if err := c.populate(ctx, dst, files, notify, &total); err != nil {
		return "", err
	}
	// This first-run page can consume a Quick Play request. Keep the user's
	// accessibility choices intact and never overwrite pack settings.
	if q.SkipIntro {
		if _, e := dst.Lstat("minecraft/options.txt"); errors.Is(e, os.ErrNotExist) {
			if e = newMetadata(dst, "minecraft/options.txt", []byte("onboardAccessibility:false\n")); e != nil {
				return "", e
			}
		} else if e != nil {
			return "", e
		}
	}
	game := map[string]any{"uid": "net.minecraft", "version": p.Game}
	parts := []map[string]any{}
	if isVanillaOverhaul164(p) {
		// Prism's 1.6.4 metadata suggests LWJGL 2. A direct first launch
		// can omit it from the classpath unless the dependency is explicit.
		const lwjgl = "2.9.4-nightly-20150209"
		parts = append(parts, map[string]any{"uid": "org.lwjgl", "version": lwjgl, "dependencyOnly": true})
		game["cachedRequires"] = []map[string]string{{"uid": "org.lwjgl", "suggests": lwjgl}}
	}
	parts = append(parts, game)
	if uid := uids[p.Loader]; uid != "" {
		parts = append(parts, map[string]any{"uid": uid, "version": p.LoaderVersion})
	}
	raw, err := json.Marshal(map[string]any{"formatVersion": 1, "components": parts})
	if err != nil {
		return "", err
	}
	if err = newMetadata(dst, "mmc-pack.json", raw); err != nil {
		return "", err
	}
	if pairedRelease(q, p) && len(q.Token) == 64 && q.Options == "" {
		if e := newMetadata(dst, "harbor.technic", []byte(q.Project+"@"+q.Version)); e != nil {
			return "", e
		}
		digest, e := pairedFingerprint(ctx, dst, q.Token)
		if e != nil {
			return "", e
		}
		if e = newMetadata(dst, "harbor.pair", []byte(q.Token+" "+digest)); e != nil {
			return "", e
		}
	}
	cfg := "[General]\nConfigVersion=1.3\nInstanceType=OneSix\nname=" + q.Target + "\n"
	if (p.ManagedType == "modrinth" || p.ManagedType == "flame") && gameVersion.MatchString(p.ManagedID) && gameVersion.MatchString(p.ManagedVersion) {
		cfg += "ManagedPack=true\nManagedPackType=" + p.ManagedType + "\nManagedPackID=" + p.ManagedID + "\nManagedPackVersionID=" + p.ManagedVersion + "\n"
	}
	if p.ManagedType == "modrinth" && packHash(p.ReleaseDigest, 128) {
		if err = newMetadata(dst, "harbor.sha512", []byte(p.ReleaseDigest)); err != nil {
			return "", err
		}
	}
	if err = newMetadata(dst, "harbor.pending", []byte(cfg)); err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = check(); err != nil {
		return "", err
	}
	current, err := os.Stat(rootPath)
	if err != nil || !os.SameFile(original, current) {
		return "", errors.New("The Prism library changed. Refresh and retry.")
	}
	if _, e := dst.Lstat("instance.cfg"); !errors.Is(e, os.ErrNotExist) || !sameStage() {
		return "", errors.New("The profile changed. Refresh and try again.")
	}
	if err = dst.Rename("harbor.pending", "instance.cfg"); err != nil {
		return "", err
	}
	published = true
	return id, nil
}
