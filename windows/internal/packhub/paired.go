package packhub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func pairedRelease(q Request, p Plan) bool {
	return q.Source == "technic" && p.Game == "1.12.2" && p.Loader == "forge" && p.LoaderVersion == "14.23.5.2860" &&
		((q.Project == "tekkit-2" && q.Version == "1.2.6") || (q.Project == "hexxit-ii" && q.Version == "1.6.1"))
}

// Prism populates display caches and resolves the Minecraft LWJGL dependency
// on first launch. Accept only those additions to the pinned component list.
func pairedComponents(root *os.Root) bool {
	const name = "mmc-pack.json"
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return false
	}
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(st, current) {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	var pack struct {
		Format     int              `json:"formatVersion"`
		Components []map[string]any `json:"components"`
	}
	if err != nil || int64(len(data)) != st.Size() || json.Unmarshal(data, &pack) != nil || pack.Format != 1 {
		return false
	}
	c := pack.Components
	for _, item := range c {
		for key := range item {
			if key != "uid" && key != "version" && key != "dependencyOnly" && !strings.HasPrefix(key, "cached") {
				return false
			}
		}
	}
	if len(c) == 3 && c[0]["uid"] == "org.lwjgl" && c[0]["version"] == "2.9.4-nightly-20150209" && c[0]["dependencyOnly"] == true {
		c = c[1:]
	}
	return len(c) == 2 && c[0]["uid"] == "net.minecraft" && c[0]["version"] == "1.12.2" && c[1]["uid"] == "net.minecraftforge" && c[1]["version"] == "14.23.5.2860" && c[0]["dependencyOnly"] == nil && c[1]["dependencyOnly"] == nil
}

// A receipt is only a local reuse hint. Never overwrite or launch an
// existing instance. Changed mods or components require a separate copy.
func pairedFingerprint(ctx context.Context, root *os.Root, token string) (string, error) {
	digest, repo, err := pairedDigests(ctx, root, token)
	if err != nil {
		return "", err
	}
	// Forge 14.23.5.2860 extracts nested JARs and .meta files on first
	// launch. Pin the complete extracted file set together with the release
	// marker, so even the smaller Tekkit set cannot stand in for Hexxit's.
	switch repo {
	case "", // pristine install
		"1a7b260bde1e0007b573d07a4e70985f39ff2433f1cc31af557aa23370be8bdf", // tekkit-2@1.2.6
		"c8c25eea05771f2dbb169d1eec0886e0f2f93131c665795e594a600e5d12c681": // hexxit-ii@1.6.1
		return digest, nil
	}
	return "", fs.ErrInvalid
}

func pairedDigests(ctx context.Context, root *os.Root, token string) (string, string, error) {
	h := sha256.New()
	repo := sha256.New()
	hasRepo := false
	fmt.Fprintln(h, token)
	var total int64
	entries := 0
	add := func(dst io.Writer, name string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxFile || info.Size() < 0 || total+info.Size() > maxTotal+(1<<20) {
			return fs.ErrInvalid
		}
		total += info.Size()
		f, err := root.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		opened, err := f.Stat()
		if err != nil || !os.SameFile(info, opened) {
			return fs.ErrInvalid
		}
		fmt.Fprintf(dst, "%q %d\n", name, info.Size())
		if n, e := io.Copy(dst, io.LimitReader(f, info.Size()+1)); e != nil || n != info.Size() {
			return fs.ErrInvalid
		}
		return nil
	}
	if err := add(io.MultiWriter(h, repo), "harbor.technic"); err != nil {
		return "", "", err
	}
	if !pairedComponents(root) {
		return "", "", fs.ErrInvalid
	}
	for _, dir := range []string{"minecraft", "minecraft/mods"} {
		if st, e := root.Lstat(dir); e != nil || !st.IsDir() {
			return "", "", fs.ErrInvalid
		}
	}
	err := fs.WalkDir(root.FS(), "minecraft/mods", func(path string, d fs.DirEntry, err error) error {
		entries++
		if err != nil || entries > 4096 || !safePath(path) {
			return fs.ErrInvalid
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasPrefix(path, "minecraft/mods/memory_repo/") {
			hasRepo = true
			return add(repo, path)
		}
		return add(h, path)
	})
	if err != nil {
		return "", "", err
	}
	var repoDigest string
	if hasRepo {
		repoDigest = hex.EncodeToString(repo.Sum(nil))
	}
	return hex.EncodeToString(h.Sum(nil)), repoDigest, nil
}

func reusableClient(ctx context.Context, dir, token string) string {
	return VerifiedPair(ctx, dir, token, "")
}

// VerifiedPair checks the installed mods and components against a local Pack
// Hub review. With an ID, never substitute a different profile after approval.
func VerifiedPair(ctx context.Context, dir, token, id string) string {
	if len(token) != 64 {
		return ""
	}
	root, err := checkedRoot(dir)
	if err != nil {
		return ""
	}
	defer root.Close()
	names, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return ""
	}
	checked := 0
	for _, n := range names {
		if ctx.Err() != nil || checked >= 4 {
			break
		}
		if id != "" && n.Name() != id || !n.IsDir() || !strings.HasPrefix(n.Name(), "Harbor-") || !safePath(n.Name()) {
			continue
		}
		entry := filepath.Join(n.Name(), "harbor.pair")
		if st, e := root.Lstat(entry); e != nil || !st.Mode().IsRegular() || st.Size() != 129 {
			continue
		}
		if st, e := root.Lstat(filepath.Join(n.Name(), "instance.cfg")); e != nil || !st.Mode().IsRegular() {
			continue
		}
		b, e := root.ReadFile(entry)
		if e != nil || !strings.HasPrefix(string(b), token+" ") {
			continue
		}
		checked++
		child, e := root.OpenRoot(n.Name())
		if e != nil {
			continue
		}
		digest, e := pairedFingerprint(ctx, child, token)
		child.Close()
		if e == nil && string(b) == token+" "+digest {
			return n.Name()
		}
	}
	return ""
}
