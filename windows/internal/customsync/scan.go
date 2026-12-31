package customsync

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// File describes an enabled host JAR. SHA1 is for mrpack compatibility only.
type File struct {
	Name   string
	SHA512 string
	Size   int64
	SHA1   string
}

var (
	stagedName  = regexp.MustCompile("^(?:[0-9a-f]{32}|[0-9a-f]{128})[.]jar$")
	fabricID    = regexp.MustCompile("^[a-z][a-z0-9_-]{1,63}$")
	scanUnsafe  = errors.New("Check the server mods folder for links, unsupported files or ambiguous names.")
	scanChanged = errors.New("The server mods folder changed or could not be read. Scan it again.")
	scanLimit   = errors.New("Use 1–500 enabled mods, up to 256 MiB each and 1,536 MiB total.")
	scanInvalid = errors.New("An enabled server mod is not a readable JAR.")
	scanName    = regexp.MustCompile(`^[a-zA-Z0-9_+@() .\[\],!~&'’§-]{1,156}\.jar$`)
	scanDevice  = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)
)

// Scan inventories an existing server mods directory without extracting or
// executing anything. Never return a partial list or leak local paths in errors.
func Scan(ctx context.Context, modsDir string) ([]File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(modsDir)
	if modsDir == "" || err != nil || strings.HasPrefix(dir, `\\`) {
		return nil, scanUnsafe
	}
	before := scanDirectory(dir)
	if before == nil {
		return nil, scanUnsafe
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, scanChanged
	}
	defer root.Close()
	if opened, err := root.Stat("."); err != nil || !scanSame(before, opened) {
		return nil, scanChanged
	}

	list, err := scanList(ctx, root)
	if err != nil {
		return nil, err
	}
	files := make([]File, 0, len(list.names))
	seen := make(map[string]bool)
	buf := make([]byte, 128<<10)
	for _, name := range list.names {
		file, err := scanJar(ctx, root, name, list.entries[name], buf)
		if err != nil {
			return nil, err
		}
		if seen[file.SHA512] {
			return nil, errors.New("Remove duplicate copies of the same server mod.")
		}
		seen[file.SHA512] = true
		files = append(files, file)
	}

	// Recheck the whole inventory, including files hashed early in the scan.
	after, err := scanList(ctx, root)
	if err != nil {
		return nil, err
	}
	if len(list.entries) != len(after.entries) || !scanSame(before, scanDirectory(dir)) {
		return nil, scanChanged
	}
	for name, st := range list.entries {
		if !scanSame(st, after.entries[name]) {
			return nil, scanChanged
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return files, nil
}

// Check every ancestor before opening the root. A junction in the world path
// would otherwise resolve outside the host's own server directory.
func scanDirectory(dir string) os.FileInfo {
	var paths []string
	for p := dir; ; p = filepath.Dir(p) {
		paths = append(paths, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	var st os.FileInfo
	for _, p := range slices.Backward(paths) {
		var err error
		st, err = os.Lstat(p)
		if err != nil || !st.IsDir() || scanReparse(st) {
			return nil
		}
	}
	return st
}

func scanSame(a, b os.FileInfo) bool {
	return b != nil && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

type scanListing struct {
	entries map[string]os.FileInfo
	names   []string
	total   int64
}

func scanList(ctx context.Context, root *os.Root) (*scanListing, error) {
	list := &scanListing{entries: make(map[string]os.FileInfo)}
	if err := list.walk(ctx, root, ".", 0); err != nil {
		return nil, err
	}
	if len(list.names) == 0 {
		return nil, scanLimit
	}
	slices.Sort(list.names)
	return list, nil
}

func (l *scanListing) walk(ctx context.Context, root *os.Root, dir string, depth int) error {
	if depth > 8 {
		return scanUnsafe
	}
	d, err := root.OpenFile(dir, os.O_RDONLY|scanOpenFlags, 0)
	if err != nil {
		return scanChanged
	}
	defer d.Close()
	if dir != "." {
		if opened, err := d.Stat(); err != nil || !scanSame(l.entries[dir], opened) {
			return scanChanged
		}
	}
	keys := map[string]bool{}
	for {
		items, err := d.ReadDir(128)
		if err != nil && err != io.EOF {
			return scanChanged
		}
		for _, item := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := item.Name()
			key := strings.ToLower(name)
			if len(l.entries) >= 4096 || keys[key] || strings.TrimRight(name, " .") != name ||
				strings.ContainsAny(name, `\:`) || key == "mod_list.json" {
				return scanUnsafe
			}
			keys[key] = true
			path := filepath.Join(dir, name)
			st, e := root.Lstat(path)
			if e != nil || scanReparse(st) {
				return scanUnsafe
			}
			l.entries[path] = st
			if st.IsDir() {
				if strings.HasSuffix(key, ".jar") {
					return scanUnsafe
				}
				if e := l.walk(ctx, root, path, depth+1); e != nil {
					return e
				}
				continue
			}
			if !st.Mode().IsRegular() || !scanSingle(root, path, st) {
				return scanUnsafe
			}
			// Loaders can use these formats or versioned subfolders, which a
			// flat manifest of enabled JARs cannot faithfully represent.
			switch filepath.Ext(key) {
			case ".zip", ".litemod", ".part", ".crdownload", ".download":
				return scanUnsafe
			case ".jar":
				stem, _, _ := strings.Cut(name, ".")
				if depth != 0 || strings.TrimLeft(name, " .") != name || !scanName.MatchString(name) ||
					len(name) > 215 || scanDevice.MatchString(strings.TrimRight(stem, " ")) {
					return scanUnsafe
				}
				l.total += st.Size()
				if len(l.names) >= 500 || st.Size() <= 0 || st.Size() > 256<<20 || l.total > 1536<<20 {
					return scanLimit
				}
				l.names = append(l.names, name)
			}
		}
		if err == io.EOF {
			return nil
		}
	}
}

func scanJar(ctx context.Context, root *os.Root, name string, st os.FileInfo, buf []byte) (File, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|scanOpenFlags, 0)
	if err != nil {
		return File{}, scanChanged
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !scanSame(st, opened) {
		return File{}, scanChanged
	}

	// Bound central-directory parsing independently of the file size. This
	// is a structural check only. The JAR's code and contents remain untrusted.
	z, err := zip.NewReader(&scanReader{f, 8 << 20}, st.Size())
	if err != nil || len(z.File) == 0 || len(z.File) > 65536 {
		return File{}, scanInvalid
	}
	var signature [4]byte
	if _, err := f.ReadAt(signature[:], 0); err != nil || string(signature[:]) != "PK\x03\x04" {
		return File{}, scanInvalid
	}
	regular := false
	seen := make(map[string]bool, len(z.File))
	for _, entry := range z.File {
		member := strings.TrimSuffix(entry.Name, "/")
		if seen[member] || member == "." || !fs.ValidPath(member) || strings.ContainsAny(member, "\\:\x00") ||
			entry.CompressedSize64 > uint64(st.Size()) ||
			entry.Flags&1 != 0 || (!entry.Mode().IsRegular() && !entry.Mode().IsDir()) ||
			(entry.Method != zip.Deflate && entry.Method != zip.Store) {
			return File{}, scanInvalid
		}
		seen[member] = true
		regular = regular || entry.Mode().IsRegular()
	}
	if !regular {
		return File{}, scanInvalid
	}

	// Staged JARs often have only a checksum for a filename. An optional
	// local display hint never participates in identifying the published mod.
	if stagedName.MatchString(name) {
		name = stagedLabel(z, name)
	}
	h, legacy := sha512.New(), sha1.New()
	r := io.LimitReader(f, st.Size()+1)
	var n int64
	for {
		if err := ctx.Err(); err != nil {
			return File{}, err
		}
		count, err := r.Read(buf)
		h.Write(buf[:count])
		legacy.Write(buf[:count])
		n += int64(count)
		if err == io.EOF {
			break
		}
		if err != nil {
			return File{}, scanChanged
		}
	}
	if after, err := f.Stat(); err != nil || n != st.Size() || !scanSame(st, after) {
		return File{}, scanChanged
	}
	return File{Name: name, SHA512: hex.EncodeToString(h.Sum(nil)), SHA1: hex.EncodeToString(legacy.Sum(nil)), Size: n}, nil
}

type scanReader struct {
	io.ReaderAt
	remaining int
}

func (r *scanReader) ReadAt(p []byte, off int64) (int, error) {
	if len(p) > r.remaining {
		return 0, scanInvalid
	}
	r.remaining -= len(p)
	return r.ReaderAt.ReadAt(p, off)
}

func stagedLabel(z *zip.Reader, name string) string {
	for _, entry := range z.File {
		if entry.Name != "fabric.mod.json" || entry.UncompressedSize64 > 64<<10 || entry.CompressedSize64 > 128<<10 {
			continue
		}
		r, e := entry.Open()
		if e != nil {
			break
		}
		raw, e := io.ReadAll(io.LimitReader(r, 65537))
		r.Close()
		var data struct {
			ID string `json:"id"`
		}
		if e == nil && len(raw) <= 65536 && json.Unmarshal(raw, &data) == nil && fabricID.MatchString(data.ID) {
			return data.ID + " (" + name[:12] + "…)"
		}
	}
	return name[:12] + "….jar"
}
