package launcher

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// Mojang's runtime catalog is a live HTTPS index. Each selected package
// manifest and each raw file in it must match the preceding SHA-1 and size.
const runtimeCatalog = metadataBase + "/v1/products/java-runtime/2ec0cc96c44e5a76b9c8b7c39df7210883d12871/all.json"

type runtimeRelease struct {
	Manifest     download
	Version      struct{ Name string }
	Availability struct{ Progress int }
}

type runtimeEntry struct {
	Type, Target string
	Executable   bool
	Downloads    struct{ Raw download }
}

var (
	javaVersionName = regexp.MustCompile(`^([1-9][0-9]?)(?:[.u][0-9][0-9a-zA-Z.-]*)?$`)
	javaRawURL      = regexp.MustCompile(`^https://piston-data\.mojang\.com/v1/objects/([a-f0-9]{40})/[a-zA-Z0-9_](?:[a-zA-Z0-9_+.-]|%40)*$`)
)

func runtimePackage(ctx context.Context, client *http.Client, metadata []byte, system string) (download, error) {
	var version struct {
		JavaVersion struct {
			Component    string
			MajorVersion int
		}
	}
	if json.Unmarshal(metadata, &version) != nil || version.JavaVersion.MajorVersion < 1 || version.JavaVersion.Component == "" {
		return download{}, errors.New("missing Java runtime requirements")
	}
	requested := version.JavaVersion
	body, err := openDownload(ctx, client, runtimeCatalog, maxJSON)
	if err != nil {
		return download{}, err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, maxJSON+1))
	if err != nil {
		return download{}, err
	}
	var index map[string]map[string][]runtimeRelease
	if len(raw) > maxJSON || json.Unmarshal(raw, &index) != nil {
		return download{}, errors.New("invalid Mojang runtime catalog")
	}
	for _, release := range index[system][requested.Component] {
		match := javaVersionName.FindStringSubmatch(release.Version.Name)
		if release.Availability.Progress != 100 || match == nil || match[1] != strconv.Itoa(requested.MajorVersion) {
			continue
		}
		d := release.Manifest
		if !objectID.MatchString(d.SHA1) || d.Size <= 0 || d.Size > maxJSON || d.URL != metadataBase+"/v1/packages/"+d.SHA1+"/manifest.json" {
			return download{}, errors.New("invalid Mojang runtime manifest reference")
		}
		return d, nil
	}
	return download{}, fmt.Errorf("no fully released Mojang Java %d runtime for %s", requested.MajorVersion, system)
}

// Materialize internal links as copies, even for Java 8's man/ja directory
// alias. Never create a symlink or follow an on-disk link in the package.
func runtimePlan(raw []byte, executable string) (map[string]runtimeEntry, error) {
	var m struct{ Files map[string]runtimeEntry }
	if json.Unmarshal(raw, &m) != nil || len(m.Files) > 2048 || m.Files[executable].Type != "file" || !m.Files[executable].Executable || m.Files[executable].Downloads.Raw.Size <= 0 {
		return nil, errors.New("invalid Java runtime file list or missing executable")
	}
	plan := map[string]runtimeEntry{}
	seen := map[string]bool{}
	var total int64
	add := func(name string, entry runtimeEntry) error {
		key := strings.ToLower(name)
		if seen[key] || len(plan) >= 2048 || len(name) > 512 || !fs.ValidPath(name) {
			return fmt.Errorf("invalid or duplicate Java runtime path %q", name)
		}
		for _, part := range strings.Split(name, "/") {
			// Legacy Java uses @2x in two image names.
			if err := launcherLibCheckSegment(strings.ReplaceAll(part, "@", "_")); err != nil {
				return err
			}
		}
		switch entry.Type {
		case "file":
			d := entry.Downloads.Raw
			match := javaRawURL.FindStringSubmatch(d.URL)
			total += d.Size
			if match == nil || match[1] != d.SHA1 || d.Size < 0 || d.Size > 256<<20 || total > 768<<20 ||
				(d.Size == 0 && d.SHA1 != "da39a3ee5e6b4b0d3255bfef95601890afd80709") {
				return fmt.Errorf("invalid Java runtime download for %q", name)
			}
		case "directory":
		default:
			return fmt.Errorf("unsupported Java runtime entry at %q", name)
		}
		seen[key] = true
		plan[name] = entry
		return nil
	}
	for name, entry := range m.Files {
		if entry.Type != "link" {
			if err := add(name, entry); err != nil {
				return nil, err
			}
			continue
		}
		target := path.Join(path.Dir(name), entry.Target)
		if entry.Target == "" || path.IsAbs(entry.Target) || strings.ContainsAny(entry.Target, "\\:") || !fs.ValidPath(target) {
			return nil, errors.New("unsafe Java runtime link")
		}
		dest := m.Files[target]
		if err := add(name, dest); err != nil {
			return nil, err
		}
		if dest.Type == "directory" {
			for child, item := range m.Files {
				if strings.HasPrefix(child, target+"/") {
					if err := add(name+child[len(target):], item); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	for name := range plan {
		if dir := path.Dir(name); dir != "." && plan[dir].Type != "directory" {
			return nil, fmt.Errorf("missing Java runtime parent for %q", name)
		}
	}
	return plan, nil
}

func provisionRuntime(ctx context.Context, cache string, metadata []byte, platform, arch string, transport http.RoundTripper) (string, error) {
	system, exe := "linux", "bin/java"
	if platform == "windows" {
		system, exe = "windows-x64", "bin/java.exe"
	} else if platform != "linux" {
		return "", errors.New("unsupported Java runtime platform")
	}
	if arch != "amd64" {
		return "", errors.New("unsupported Java runtime architecture")
	}
	client := downloadClient(transport)
	d, err := runtimePackage(ctx, client, metadata, system)
	if err != nil {
		return "", err
	}
	root, err := openCache(cache)
	if err != nil {
		return "", err
	}
	defer root.Close()
	var raw bytes.Buffer
	if err := cacheDownload(ctx, client, root, d.SHA1+".json", d, &raw); err != nil {
		return "", err
	}
	plan, err := runtimePlan(raw.Bytes(), exe)
	if err != nil {
		return "", err
	}
	name := "java-" + d.SHA1
	location := filepath.Join(cache, name, filepath.FromSlash(exe))
	var damaged os.FileInfo
	if info, err := root.Lstat(name); err == nil {
		if !info.IsDir() {
			return "", errors.New("expected a private Java runtime directory")
		}
		existing, err := root.OpenRoot(name)
		if err != nil {
			return "", err
		}
		err = checkRuntime(ctx, existing, plan)
		existing.Close()
		if err == nil {
			return location, nil
		}
		if !errors.Is(err, errRuntimeDamage) || ctx.Err() != nil {
			return "", err
		}
		damaged = info
	} else if !os.IsNotExist(err) {
		return "", err
	}
	stage := ".java-" + rand.Text()
	if err := root.Mkdir(stage, 0700); err != nil {
		return "", err
	}
	defer root.RemoveAll(stage)
	out, err := root.OpenRoot(stage)
	if err != nil {
		return "", err
	}
	err = installRuntime(ctx, client, out, root, plan)
	if err == nil {
		err = checkRuntime(ctx, out, plan)
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	backup := ""
	if damaged != nil {
		current, e := root.Lstat(name)
		if e != nil || !os.SameFile(damaged, current) {
			return "", errors.New("Java folder changed during repair")
		}
		// Keep unexpected files in quarantine, outside the classpath.
		backup = ".damaged-" + name + "-" + rand.Text()
		if e = root.Rename(name, backup); e != nil {
			return "", e
		}
	}
	if err := root.Rename(stage, name); err != nil {
		if backup != "" {
			err = errors.Join(err, root.Rename(backup, name))
		}
		return "", err
	}
	for _, item := range plan {
		if item.Type == "file" {
			_ = root.Remove(".runtime-" + item.Downloads.Raw.SHA1)
		}
	}
	return location, nil
}

var errRuntimeDamage = errors.New("damaged Java runtime")

// Check the complete tree, including additional files which could affect JVM
// startup despite every expected file still having the correct hash.
func checkRuntime(ctx context.Context, root *os.Root, plan map[string]runtimeEntry) error {
	count := 0
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		count++
		item := plan[name]
		if entry.IsDir() && item.Type == "directory" {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return errors.New("link in Java runtime")
		}
		if item.Type != "file" || !entry.Type().IsRegular() {
			return fmt.Errorf("%w: unexpected runtime entry %q", errRuntimeDamage, name)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		d := item.Downloads.Raw
		if info.Size() != d.Size || (runtime.GOOS != "windows" && item.Executable && info.Mode()&0100 == 0) {
			return fmt.Errorf("%w: invalid runtime file %q", errRuntimeDamage, name)
		}
		f, err := root.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		if err = d.verify(nativesReader{ctx, f}, io.Discard, d.Size); err != nil {
			return errors.Join(errRuntimeDamage, err)
		}
		return nil
	})
	if err == nil && count != len(plan) {
		return errRuntimeDamage
	}
	return err
}

func installRuntime(ctx context.Context, client *http.Client, root, cache *os.Root, plan map[string]runtimeEntry) error {
	groups := map[string][]string{}
	for name, entry := range plan {
		if entry.Type == "directory" {
			if err := root.MkdirAll(name, 0700); err != nil {
				return err
			}
		} else {
			id := entry.Downloads.Raw.SHA1
			groups[id] = append(groups[id], name)
		}
	}
	// One transfer per distinct object, with bounded simultaneous requests.
	jobs := make(chan []string, len(groups))
	for _, names := range groups {
		jobs <- names
	}
	close(jobs)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var workers sync.WaitGroup
	for range min(6, len(groups)) {
		workers.Go(func() {
			for names := range jobs {
				d := plan[names[0]].Downloads.Raw
				src := ".runtime-" + d.SHA1
				if ctx.Err() != nil {
					return
				}
				if err := cacheDownload(ctx, client, cache, src, d, nil); err != nil {
					cancel(err)
					return
				}
				for _, name := range names {
					if ctx.Err() != nil {
						return
					}
					if err := writeRuntimeFile(ctx, root, cache, src, name, plan[name]); err != nil {
						cancel(fmt.Errorf("install Java runtime file %s: %w", name, err))
						return
					}
				}
			}
		})
	}
	workers.Wait()
	return context.Cause(ctx)
}

func writeRuntimeFile(ctx context.Context, root, cache *os.Root, src, name string, item runtimeEntry) error {
	d := item.Downloads.Raw
	input, err := cache.Open(src)
	if err != nil {
		return err
	}
	defer input.Close()
	mode := os.FileMode(0600)
	if item.Executable {
		mode = 0700
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	err = d.verify(nativesReader{ctx, input}, f, d.Size)
	return errors.Join(err, f.Close())
}
