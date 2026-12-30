package packhub

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const maxClientArchive = 256 << 20

var (
	badClientArchive = errors.New("The client pack is invalid, ambiguous or exceeds the import limits.")
	staleArchive     = errors.New("Refresh Downloads and select an unchanged ZIP or MRPACK file.")
	clientVersion    = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._+-]{0,79}$")
	localArchiveID   = regexp.MustCompile("^[a-f0-9]{64}$")
)

func packLabel(s string, n int) string {
	clean := []rune(strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) || unicode.IsSpace(r) }), " "))
	return string(clean[:min(len(clean), n)])
}

type localPacks struct{ Client }

func Local(c Client) Provider { return localPacks{c} }

// Neither search nor resolution accepts a path. Rebuild the opaque selection
// from ordinary entries in the host's Downloads directory on every request.
func (p localPacks) root() (*os.Root, error) {
	root, err := checkedRoot(p.Downloads)
	if err != nil {
		return nil, staleArchive
	}
	return root, nil
}

type localEntry struct {
	name, id string
	info     fs.FileInfo
}

func localEntries(ctx context.Context, root *os.Root, query string) ([]localEntry, error) {
	d, err := root.Open(".")
	if err != nil {
		return nil, staleArchive
	}
	defer d.Close()
	entries, err := d.ReadDir(16385)
	if err != nil && err != io.EOF || len(entries) > 16384 {
		return nil, errors.New("Downloads is unreadable or contains over 16,384 items.")
	}
	var rows []localEntry
	query = strings.ToLower(strings.TrimSpace(query))
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := e.Name()
		ext := strings.ToLower(path.Ext(name))
		if ext != ".mrpack" && ext != ".zip" || strings.HasPrefix(name, ".") || !safePath(name) ||
			!strings.Contains(strings.ToLower(name), query) {
			continue
		}
		st, err := root.Lstat(name)
		if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > maxClientArchive {
			continue
		}
		token := sha256.Sum256([]byte(fmt.Sprintf("%q %d %d", name, st.Size(), st.ModTime().UnixNano())))
		rows = append(rows, localEntry{name, hex.EncodeToString(token[:]), st})
	}
	slices.SortStableFunc(rows, func(a, b localEntry) int { return b.info.ModTime().Compare(a.info.ModTime()) })
	return rows, nil
}

func (p localPacks) Search(ctx context.Context, q string) ([]Pack, error) {
	root, err := p.root()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rows, err := localEntries(ctx, root, q)
	if err != nil {
		return nil, err
	}
	out := []Pack{}
	for _, row := range rows[:min(100, len(rows))] {
		out = append(out, Pack{ID: row.id, Name: row.name, Description: "Local archive. Check its source before installing. CurseForge manifests need an API key.", Author: "Downloads"})
	}
	return out, nil
}

func (p localPacks) read(ctx context.Context, id string) ([]byte, string, error) {
	if !localArchiveID.MatchString(id) {
		return nil, "", staleArchive
	}
	root, err := p.root()
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	entries, err := localEntries(ctx, root, "")
	if err != nil {
		return nil, "", err
	}
	for _, row := range entries {
		if row.id != id {
			continue
		}
		f, err := root.Open(row.name)
		if err != nil {
			return nil, "", staleArchive
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !os.SameFile(row.info, st) || st.Size() != row.info.Size() || !st.ModTime().Equal(row.info.ModTime()) {
			return nil, "", staleArchive
		}
		raw := make([]byte, int(st.Size()))
		for i := 0; i < len(raw); i += 1 << 20 {
			if err := ctx.Err(); err != nil {
				return nil, "", err
			}
			if _, err = io.ReadFull(f, raw[i:min(i+(1<<20), len(raw))]); err != nil {
				return nil, "", staleArchive
			}
		}
		end, err := f.Stat()
		if err != nil || !end.ModTime().Equal(st.ModTime()) || end.Size() != st.Size() {
			return nil, "", staleArchive
		}
		return raw, row.name, nil
	}
	return nil, "", staleArchive
}

func (p localPacks) Versions(ctx context.Context, id string) ([]Version, error) {
	raw, name, err := p.read(ctx, id)
	if err != nil {
		return nil, err
	}
	arc, err := openClientArchive(raw)
	if err != nil {
		return nil, err
	}
	plan, err := arc.parse(ctx, p.Client, true)
	if err != nil {
		return nil, err
	}
	return []Version{{ID: fmt.Sprintf("%x", sha256.Sum256(raw)), Name: packLabel(name, 255), Game: plan.Game, Loader: plan.Loader}}, nil
}

func (p localPacks) Resolve(ctx context.Context, id, version string) (Plan, error) {
	raw, name, err := p.read(ctx, id)
	if err != nil {
		return Plan{}, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != version {
		return Plan{}, staleArchive
	}
	arc, err := openClientArchive(raw)
	if err != nil {
		return Plan{}, err
	}
	plan, err := arc.parse(ctx, p.Client, false)
	if err != nil {
		return Plan{}, err
	}
	if plan.Name == "" {
		plan.Name = packLabel(strings.TrimSuffix(name, path.Ext(name)), 100)
	}
	return plan, nil
}

// Cap central-directory work before archive/zip materializes its entry list.
type clientZipReader struct {
	io.ReaderAt
	budget int
}

func (r *clientZipReader) ReadAt(p []byte, off int64) (int, error) {
	if r.budget >= 0 {
		if len(p) > r.budget {
			return 0, badClientArchive
		}
		r.budget -= len(p)
	}
	return r.ReaderAt.ReadAt(p, off)
}

type clientArchive struct {
	files    []*zip.File
	prefix   string
	manifest *zip.File
}

func openClientArchive(raw []byte) (clientArchive, error) {
	var arc clientArchive
	r := &clientZipReader{bytes.NewReader(raw), 8 << 20}
	z, err := zip.NewReader(r, int64(len(raw)))
	if err != nil || len(z.File) > 16384 {
		return arc, badClientArchive
	}
	r.budget = -1
	seen := map[string]bool{}
	var total uint64
	var nested []*zip.File
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !fs.ValidPath(name) || name == "." || len(name) > 1024 || strings.ContainsAny(name, "\\:\x00") ||
			f.Flags&1 != 0 || (!f.Mode().IsRegular() && !f.Mode().IsDir()) || f.UncompressedSize64 > (2<<30)-total {
			return arc, badClientArchive
		}
		total += f.UncompressedSize64
		if f.Mode().IsDir() {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			return arc, badClientArchive
		}
		seen[key] = true
		if strings.Count(name, "/") <= 1 {
			switch path.Base(name) {
			case "manifest.json", "modrinth.index.json", "mmc-pack.json":
				if strings.Contains(name, "/") {
					nested = append(nested, f)
				} else {
					if arc.manifest != nil {
						return arc, badClientArchive
					}
					arc.manifest = f
				}
			}
		}
		arc.files = append(arc.files, f)
	}
	// A managed Prism export may also include mrpack/modrinth.index.json.
	// Prefer a root manifest, otherwise accept one unambiguous enclosing folder.
	if arc.manifest == nil && len(nested) == 1 {
		arc.manifest = nested[0]
		arc.prefix = path.Dir(arc.manifest.Name) + "/"
	}
	if arc.manifest == nil || arc.manifest.UncompressedSize64 > 8<<20 {
		return arc, badClientArchive
	}
	return arc, nil
}

func readClientEntry(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, badClientArchive
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, int64(f.UncompressedSize64)+1))
	if err != nil || uint64(len(data)) != f.UncompressedSize64 {
		return nil, badClientArchive
	}
	return data, nil
}

func (arc clientArchive) parse(ctx context.Context, c Client, preview bool) (Plan, error) {
	raw, err := readClientEntry(arc.manifest)
	if err != nil {
		return Plan{}, err
	}
	switch path.Base(arc.manifest.Name) {
	case "modrinth.index.json":
		return arc.modrinth(ctx, raw, preview)
	case "manifest.json":
		return arc.curse(ctx, c, raw, preview)
	}
	// Reconstruct only the standard components. Never import instance.cfg,
	// patches, Java settings, commands, accounts, saves or launcher metadata.
	var mmc struct {
		FormatVersion int
		Components    []struct {
			UID, Version string
			Disabled     bool
		}
	}
	if json.Unmarshal(raw, &mmc) != nil || mmc.FormatVersion != 1 {
		return Plan{}, badClientArchive
	}
	plan := Plan{Loader: "vanilla", Warnings: []string{"Prism ZIPs import ordinary mods, resource ZIPs and options. Launcher commands, private settings, mod configs and worlds stay out."}}
	for _, part := range mmc.Components {
		if part.Disabled {
			continue
		}
		var loader string
		switch part.UID {
		case "net.minecraft":
			if plan.Game != "" {
				return Plan{}, badClientArchive
			}
			plan.Game = part.Version
			continue
		case "net.fabricmc.fabric-loader":
			loader = "fabric"
		case "org.quiltmc.quilt-loader":
			loader = "quilt"
		case "net.minecraftforge", "net.minecraftforge.forge":
			loader = "forge"
		case "net.neoforged", "net.neoforged.neoforge":
			loader = "neoforge"
		case "org.lwjgl", "org.lwjgl3", "net.fabricmc.intermediary":
			continue
		default:
			return Plan{}, errors.New("This archive needs custom Prism components. Import it directly in Prism.")
		}
		if plan.Loader != "vanilla" || !clientVersion.MatchString(part.Version) {
			return Plan{}, badClientArchive
		}
		plan.Loader, plan.LoaderVersion = loader, part.Version
	}
	if !clientVersion.MatchString(plan.Game) {
		return Plan{}, badClientArchive
	}
	if preview {
		return plan, nil
	}
	return arc.overrides(ctx, plan, "minecraft/", ".minecraft/")
}

// A personal instance can contain an account mod's private configuration.
// Only carry resource ZIPs, ordinary mod binaries and graphics/control options
// from this format. Published packs keep their own authored overrides.
func prismArchiveFile(name string) bool {
	name = strings.ToLower(name)
	if name == "options.txt" || name == "optionsof.txt" || name == "optionsshaders.txt" {
		return true
	}
	folder, leaf, ok := strings.Cut(name, "/")
	if !ok || strings.Contains(leaf, "/") {
		return false
	}
	switch folder {
	case "mods":
		return strings.HasSuffix(strings.TrimSuffix(leaf, ".disabled"), ".jar")
	case "resourcepacks", "shaderpacks", "texturepacks":
		return strings.HasSuffix(strings.TrimSuffix(leaf, ".disabled"), ".zip")
	}
	return false
}

func (arc clientArchive) overrides(ctx context.Context, plan Plan, folders ...string) (Plan, error) {
	seen := map[string]int{}
	mr := path.Base(arc.manifest.Name) == "modrinth.index.json"
	for i, f := range plan.Files {
		seen[strings.ToLower(f.Path)] = i
	}
	var size uint64
	skipped := 0
	prism := path.Base(arc.manifest.Name) == "mmc-pack.json"
	for _, folder := range folders {
		for _, f := range arc.files {
			if err := ctx.Err(); err != nil {
				return Plan{}, err
			}
			dest, ok := strings.CutPrefix(f.Name, arc.prefix+folder)
			if !ok {
				continue
			}
			if !allowFile(dest) || (prism && !prismArchiveFile(dest)) {
				skipped++
				continue
			}
			key := strings.ToLower(dest)
			prev, overlap := seen[key]
			if overlap && (!mr || plan.Files[prev].Path != dest) || f.UncompressedSize64 > (128<<20)-size || (!overlap && len(plan.Files) >= 4096) {
				return Plan{}, badClientArchive
			}
			size += f.UncompressedSize64
			data, err := readClientEntry(f)
			if err != nil {
				return Plan{}, err
			}
			replacement := File{Path: dest, Data: data, Size: int64(len(data))}
			if overlap {
				plan.Files[prev] = replacement
			} else {
				seen[key] = len(plan.Files)
				plan.Files = append(plan.Files, replacement)
			}
		}
	}
	if skipped > 0 {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("%d unsupported or private archive files skipped.", skipped))
	}
	return plan, nil
}
