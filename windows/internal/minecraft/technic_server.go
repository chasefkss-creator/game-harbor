package minecraft

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Two official Technic server releases, checked as whole archives. They are
// not part of the release or loader catalogs, so no import, export, invite or
// Vanilla world can select Minecraft 1.12.2 through them.
const (
	technicGame   = "1.12.2"
	technicForge  = "14.23.5.2860"
	technicLaunch = "forge-1.12.2-14.23.5.2860.jar"
	technicServer = "minecraft_server.1.12.2.jar"
	technicMarker = "harbor-server-pack"
	technicCache  = "server-packs"
	technicPart   = ".harbor-part"

	technicMaxFiles = 20000
	technicMaxFile  = 256 << 20
	technicMaxTotal = 2 << 30
)

type technicRelease struct {
	name, file string
	archive    artifact
	folders    []string // Beyond libraries, mods, config and scripts.
}

var technicReleases = []technicRelease{
	{"Tekkit 2 1.2.6", "tekkit-2-1.2.6.zip", artifact{
		url:    "https://servers.technicpack.net/Technic/servers/tekkit-2/Tekkit-2_Server_v1.2.6.zip",
		digest: "46f8b66fafbb8317dbbfde8c8575f0734b49a249a9706b93aeae0051ac323abe", size: 216099224},
		[]string{"asm"}},
	{"Hexxit II 1.6.1", "hexxit-ii-1.6.1.zip", artifact{
		url:    "https://servers.technicpack.net/Technic/servers/hexxit-2/Hexxit-II_Server_v1.6.1.zip",
		digest: "53a2ccddfdeb27e73ff9e4a3d020b66d9232d4ef5644b84c88f29e63da772ed4", size: 271398686},
		[]string{"patchouli_books", "structures"}},
}

func (r *technicRelease) pack() Pack {
	return Pack{Name: r.name, Game: technicGame, LoaderFamily: "forge", Loader: technicForge}
}

// TechnicServers lists the packs hosted from a pinned server archive.
func TechnicServers() []Pack {
	var list []Pack
	for i := range technicReleases {
		list = append(list, technicReleases[i].pack())
	}
	return list
}

// Catalog lists every pack offered on a new PC, starting with Vanilla.
func Catalog() []Pack {
	return slices.Concat([]Pack{Vanilla("")}, Presets(), TechnicServers())
}

// technic accepts only an exact built-in pack. Any added mod, code or changed
// version makes it an ordinary pack, which then fails normal validation.
func (p Pack) technic() *technicRelease {
	if len(p.Mods) != 0 {
		return nil
	}
	p.Mods = nil
	for i := range technicReleases {
		if reflect.DeepEqual(p, technicReleases[i].pack()) {
			return &technicReleases[i]
		}
	}
	return nil
}

// BundledServer reports whether the mods come inside a pinned server archive.
func (p Pack) BundledServer() bool { return p.technic() != nil }

// Release finds the Minecraft and Java version for this exact pack.
func (p Pack) Release() (Release, bool) {
	if p.technic() != nil {
		return Release{Version: technicGame, Java: 8}, true
	}
	return FindRelease(p.Game)
}

func (r *technicRelease) prepare(ctx context.Context, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	// Worlds, restored backups and trials share one verified download.
	base := filepath.Dir(dir)
	if filepath.Base(base) == "trials" {
		base = filepath.Dir(base)
	}
	cache := filepath.Join(base, technicCache)
	if err := os.Mkdir(cache, 0700); err != nil && !os.IsExist(err) {
		return errors.New("Could not create the server pack folder. Check free disk space.")
	}
	if info, err := os.Lstat(cache); err != nil || !info.IsDir() {
		return errors.New("The server-packs folder must be a local folder.")
	}
	if err := prepareArtifactFile(ctx, cache, r.file, "Technic", r.archive, downloader); err != nil {
		return fmt.Errorf("Could not prepare %s. %w", r.name, err)
	}
	z, err := zip.OpenReader(filepath.Join(cache, r.file))
	if err != nil {
		return fmt.Errorf("Could not open the %s server download. Start again to retry.", r.name)
	}
	defer z.Close()
	if err = r.install(ctx, dir, &z.Reader); errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("Setting up %s took too long. Start again to continue with the saved download.", r.name)
	}
	if err != nil {
		return err
	}
	return prepareTechnicLogging(ctx, dir)
}

// The pinned Forge manifest uses 2.15.0 paths. Install the same newer,
// hash-checked jars as the other legacy host before allowing Java to run.
func prepareTechnicLogging(ctx context.Context, dir string) error {
	for name := range legacyLogging {
		folder := dir
		for _, part := range []string{"libraries", "org", "apache", "logging", "log4j", name, "2.15.0"} {
			folder = filepath.Join(folder, part)
			if err := os.Mkdir(folder, 0700); err != nil && !os.IsExist(err) {
				return err
			}
			if st, err := os.Lstat(folder); err != nil || !st.IsDir() {
				return errors.New("Check the server logging library folder.")
			}
		}
	}
	return prepareLegacyLogging(ctx, dir)
}

type technicEntry struct {
	file *zip.File
	// Program files are rechecked at every start. Everything else is a default
	// that the owner and the mods may change after first setup.
	program bool
}

// Never extract these, even from a folder the server needs.
var technicBlocked = []string{".bat", ".cmd", ".com", ".command", ".exe", ".hta", ".lnk", ".msi", ".pif", ".ps1", ".psm1", ".reg", ".scr", ".sh", ".url", ".vbs", ".wsf"}

func technicPath(name string) bool {
	if !safePackPath(name) || !filepath.IsLocal(filepath.FromSlash(name)) || strings.ContainsAny(name, `<>"|?*`) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		stem, _, _ := strings.Cut(strings.ToLower(part), ".")
		stem = strings.TrimRight(stem, " ")
		device := len(stem) == 4 && (strings.HasPrefix(stem, "com") || strings.HasPrefix(stem, "lpt")) && stem[3] >= '0' && stem[3] <= '9'
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || device || slices.Contains([]string{"con", "prn", "aux", "nul"}, stem) {
			return false
		}
	}
	return true
}

// plan checks every member before anything is written. Unlisted root files and
// folders, such as server.properties, player lists, worlds and start scripts,
// stay in the archive.
func (r *technicRelease) plan(z *zip.Reader) ([]technicEntry, error) {
	bad := fmt.Errorf("The %s server download contains an unsafe or unexpected file. Nothing was installed.", r.name)
	if len(z.File) > technicMaxFiles {
		return nil, bad
	}
	var entries []technicEntry
	var total uint64
	seen := map[string]bool{}
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		key := strings.ToLower(name)
		if !technicPath(name) || seen[key] || f.Flags&1 != 0 || !f.Mode().IsRegular() && !f.Mode().IsDir() || f.UncompressedSize64 > technicMaxFile {
			return nil, bad
		}
		if f.Mode().IsDir() {
			continue
		}
		seen[key] = true
		if total += f.UncompressedSize64; total > technicMaxTotal {
			return nil, bad
		}
		folder, _, nested := strings.Cut(name, "/")
		if !nested {
			if name == technicLaunch || name == technicServer {
				entries = append(entries, technicEntry{f, true})
			}
			continue
		}
		if slices.Contains(technicBlocked, path.Ext(key)) || strings.HasSuffix(key, technicPart) {
			continue
		}
		switch {
		case folder == "libraries":
			if key == "libraries/org/apache/logging/log4j/log4j-core/2.15.0/log4j-core-2.15.0.jar" ||
				key == "libraries/org/apache/logging/log4j/log4j-api/2.15.0/log4j-api-2.15.0.jar" {
				continue
			}
			entries = append(entries, technicEntry{f, true})
		case folder == "mods":
			entries = append(entries, technicEntry{f, technicCode(key)})
		case folder == "config" || folder == "scripts" || slices.Contains(r.folders, folder):
			entries = append(entries, technicEntry{f, false})
		}
	}
	for _, need := range []string{technicLaunch, technicServer} {
		if !slices.ContainsFunc(entries, func(e technicEntry) bool { return e.file.Name == need }) {
			return nil, fmt.Errorf("The %s server download is incomplete.", r.name)
		}
	}
	for _, need := range []string{"libraries/", "mods/"} {
		if !slices.ContainsFunc(entries, func(e technicEntry) bool { return e.program && strings.HasPrefix(e.file.Name, need) }) {
			return nil, fmt.Errorf("The %s server download is incomplete.", r.name)
		}
	}
	return entries, nil
}

func technicCode(name string) bool {
	return slices.Contains([]string{".jar", ".zip", ".litemod"}, path.Ext(strings.ToLower(name)))
}

func (r *technicRelease) install(ctx context.Context, dir string, z *zip.Reader) error {
	entries, err := r.plan(z)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errors.New("Couldn’t open the Minecraft world folder.")
	}
	defer root.Close()

	ready := false
	if info, err := root.Lstat(technicMarker); err == nil {
		mark, err := root.ReadFile(technicMarker)
		if !info.Mode().IsRegular() || err != nil || strings.TrimSpace(string(mark)) != r.archive.digest {
			return errors.New("This world’s server files belong to a different pack. Create a new server for " + r.name + ".")
		}
		ready = true
	} else if !os.IsNotExist(err) {
		return err
	}

	wanted := map[string]bool{}
	for _, e := range entries {
		wanted[strings.ToLower(e.file.Name)] = true
	}
	if info, err := root.Lstat("mods"); err == nil {
		if !info.IsDir() {
			return errors.New("The mods folder must be a local folder.")
		}
		// Forge writes its own subfolders here. It loads mods from the top level.
		list, err := os.ReadDir(filepath.Join(dir, "mods"))
		if err != nil {
			return err
		}
		for _, item := range list {
			if technicCode(item.Name()) && !wanted["mods/"+strings.ToLower(item.Name())] {
				return fmt.Errorf("%s is not part of %s. Move it out of the server’s mods folder before starting.", item.Name(), r.name)
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if ready && !e.program {
			continue // Keep edited settings, and files the owner removed.
		}
		if err := placeMember(root, e.file); err != nil {
			return fmt.Errorf("Could not set up %s (%s). Check free disk space and any antivirus alert, then start again.", r.name, path.Base(e.file.Name))
		}
	}
	if ready {
		return nil
	}
	// Written last. An interrupted first setup starts over from the archive.
	return writeText(dir, technicMarker, r.archive.digest+"\n")
}

// placeMember leaves an identical file alone and replaces anything else whole.
func placeMember(root *os.Root, f *zip.File) error {
	if info, err := root.Lstat(f.Name); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("unexpected file type")
		}
		if sameMember(root, f, info.Size()) {
			return nil
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if folder := path.Dir(f.Name); folder != "." {
		if err := root.MkdirAll(folder, 0700); err != nil {
			return err
		}
	}
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	part := f.Name + technicPart
	if err := root.Remove(part); err != nil && !os.IsNotExist(err) {
		return err
	}
	out, err := root.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(part)
	// Reading to the end also checks the member's CRC.
	n, err := io.Copy(out, io.LimitReader(in, technicMaxFile+1))
	if err == nil && uint64(n) != f.UncompressedSize64 {
		err = errors.New("unexpected file size")
	}
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	return root.Rename(part, f.Name)
}

func sameMember(root *os.Root, f *zip.File, size int64) bool {
	if uint64(size) != f.UncompressedSize64 {
		return false
	}
	want, err := f.Open()
	if err != nil {
		return false
	}
	defer want.Close()
	got, err := root.Open(f.Name)
	if err != nil {
		return false
	}
	defer got.Close()
	a, b := make([]byte, 64<<10), make([]byte, 64<<10)
	buffered := bufio.NewReaderSize(want, 64<<10)
	for {
		n, errA := io.ReadFull(buffered, a)
		m, errB := io.ReadFull(got, b)
		if n != m || !bytes.Equal(a[:n], b[:m]) {
			return false
		}
		if errA != nil || errB != nil {
			end := func(e error) bool { return e == io.EOF || e == io.ErrUnexpectedEOF }
			return end(errA) && end(errB)
		}
	}
}

// legacyProperties uses the numeric modes and world types of Minecraft 1.12.
func (o Options) legacyProperties() string {
	level, mode := "DEFAULT", 0
	if o.Mode == "flat" {
		level = "FLAT"
	}
	if o.Mode == "flat" || o.Mode == "creative" {
		mode = 1
	}
	difficulty := slices.Index([]string{"peaceful", "easy", "normal", "hard"}, o.Difficulty)
	return fmt.Sprintf("gamemode=%d\nlevel-type=%s\nlevel-seed=%s\ndifficulty=%d\nmax-players=%d\nview-distance=%d\npvp=%t\nspawn-monsters=%t\nenable-command-block=false\nspawn-protection=0\n", mode, level, o.Seed, difficulty, o.Players, o.View, o.PVP, o.Monsters)
}
