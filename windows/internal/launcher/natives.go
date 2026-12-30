package launcher

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	nativesMaxLibraries = 512
	nativesMaxClasspath = 2 << 30
	nativesMaxJar       = 64 << 20
	nativesMaxEntries   = 4096
	nativesMaxFile      = 64 << 20
	nativesMaxTotal     = 256 << 20
)

// Shared objects may carry a version (libx.so.1). Mojang's jars also hold
// notes such as liblwjgl.so.sha1, which are not libraries.
var nativesSharedObject = regexp.MustCompile(`\.so(\.[0-9]+)*$`)

// Classpath lists what a Java process needs to load one vanilla version.
type Classpath struct {
	// Entries are absolute jar paths: libraries in metadata order, then the client.
	Entries []string
	// NativesDir is a new private directory for this call, meant for
	// java.library.path. It always exists, but holds no files for versions whose
	// natives stay on the classpath. The caller removes it after the game stops.
	NativesDir string
}

// PrepareClasspath rechecks every cached jar that client needs on platform and
// arch, and unpacks legacy natives. It never downloads: PrepareRelease must
// already have filled cache. arch describes the Java runtime, as in PlanLibraries.
func PrepareClasspath(ctx context.Context, cache string, client PreparedClient, platform, arch string) (Classpath, error) {
	if cache == "" {
		return Classpath{}, errors.New("choose a launcher cache")
	}
	cache, err := filepath.Abs(cache)
	if err != nil {
		return Classpath{}, err
	}
	files, err := PlanLibraries(client.metadata, platform, arch)
	if err != nil {
		return Classpath{}, err
	}
	if len(files) > nativesMaxLibraries {
		return Classpath{}, fmt.Errorf("unexpected Minecraft library count %d", len(files))
	}
	var total int64
	for _, file := range files {
		total += file.Size
	}
	if total > nativesMaxClasspath {
		return Classpath{}, errors.New("libraries exceed launcher size limit")
	}
	// Java would split such a path into several classpath entries.
	if separator := string(os.PathListSeparator); strings.Contains(cache, separator) {
		return Classpath{}, fmt.Errorf("launcher cache path must not contain %q", separator)
	}
	jar, err := nativesClient(cache, client)
	if err != nil {
		return Classpath{}, err
	}

	root, err := openCache(cache)
	if err != nil {
		return Classpath{}, err
	}
	defer root.Close()

	var result Classpath
	seen := map[string]bool{}
	addEntry := func(d download) error {
		if seen[d.SHA1] {
			return nil
		}
		if err := nativesVerify(ctx, root, d, io.Discard); err != nil {
			return err
		}
		seen[d.SHA1] = true
		result.Entries = append(result.Entries, filepath.Join(cache, d.SHA1+".jar"))
		return nil
	}
	var extract []LibraryFile
	for _, file := range files {
		if file.Extract {
			extract = append(extract, file)
			continue
		}
		if err := addEntry(download{SHA1: file.SHA1, Size: file.Size}); err != nil {
			return Classpath{}, fmt.Errorf("verify %s: %w", file.Name, err)
		}
	}
	if err := addEntry(jar); err != nil {
		return Classpath{}, fmt.Errorf("verify Minecraft client: %w", err)
	}

	name := "natives-" + rand.Text()
	if err := nativesExtractAll(ctx, root, name, extract, platform, arch); err != nil {
		return Classpath{}, err
	}
	result.NativesDir = filepath.Join(cache, name)
	return result, nil
}

// nativesClient checks that client is an unaltered PrepareClient result for this
// cache and returns the client jar its metadata names.
func nativesClient(cache string, client PreparedClient) (download, error) {
	digest := sha1.Sum(client.metadata)
	if filepath.Base(client.MetadataPath) != hex.EncodeToString(digest[:])+".json" {
		return download{}, errors.New("Minecraft metadata does not match its checksum")
	}
	var details versionDetails
	if err := json.Unmarshal(client.metadata, &details); err != nil {
		return download{}, fmt.Errorf("read version metadata: %w", err)
	}
	jar := details.Downloads.Client
	if details.ID == "" || details.ID != client.VersionID ||
		!objectID.MatchString(jar.SHA1) || jar.Size <= 0 || jar.Size > maxClient {
		return download{}, errors.New("invalid Minecraft client download details")
	}
	clientPath, err := filepath.Abs(client.ClientPath)
	if err != nil {
		return download{}, err
	}
	if clientPath != filepath.Join(cache, jar.SHA1+".jar") {
		return download{}, errors.New("Minecraft client was prepared in a different cache")
	}
	return jar, nil
}

type nativesReader struct {
	ctx context.Context
	io.Reader
}

func (r nativesReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// nativesVerify copies the cached jar to output while checking its published
// size and checksum. output is only trustworthy when the error is nil.
func nativesVerify(ctx context.Context, root *os.Root, d download, output io.Writer) error {
	name := d.SHA1 + ".jar"
	before, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() {
		return errors.New("expected a regular launcher cache file")
	}
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, opened) {
		return errors.New("launcher cache file changed while opening")
	}
	return d.verify(nativesReader{ctx, f}, output, d.Size)
}

// nativesExtractAll unpacks files into a new directory, name, and removes the
// directory again if any part fails.
func nativesExtractAll(ctx context.Context, root *os.Root, name string, files []LibraryFile, platform, arch string) (err error) {
	if err := root.Mkdir(name, 0700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, root.RemoveAll(name))
		}
	}()
	out, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	// Runs before the removal above: Windows cannot remove an open directory.
	defer out.Close()

	x := nativesExtractor{out: out, platform: platform, arch: arch, left: nativesMaxTotal, owners: map[string]string{}}
	for _, file := range files {
		if file.Size > nativesMaxJar {
			return fmt.Errorf("extract %s: jar is too large", file.Name)
		}
		// Unpack the very bytes that were hashed, not a second read of the file.
		var raw bytes.Buffer
		if err := nativesVerify(ctx, root, download{SHA1: file.SHA1, Size: file.Size}, &raw); err != nil {
			return fmt.Errorf("verify %s: %w", file.Name, err)
		}
		if err := x.extract(ctx, file, raw.Bytes()); err != nil {
			return fmt.Errorf("extract %s: %w", file.Name, err)
		}
	}
	return nil
}

type nativesExtractor struct {
	out            *os.Root
	platform, arch string
	left           int64             // bytes that may still be unpacked
	owners         map[string]string // lowercase output path to library name
}

func (x *nativesExtractor) extract(ctx context.Context, file LibraryFile, raw []byte) error {
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return err
	}
	if len(archive.File) > nativesMaxEntries {
		return errors.New("too many archive entries")
	}
	// Check every entry first, including those that will be skipped.
	var selected []*zip.File
	for _, entry := range archive.File {
		wanted, err := x.check(file, entry)
		if err != nil {
			return fmt.Errorf("entry %q: %w", entry.Name, err)
		}
		if wanted {
			selected = append(selected, entry)
		}
	}
	written := 0
	for _, entry := range selected {
		ok, err := x.write(ctx, entry)
		if err != nil {
			return fmt.Errorf("entry %q: %w", entry.Name, err)
		}
		if ok {
			written++
		}
	}
	if written == 0 {
		return fmt.Errorf("no native libraries for %s/%s", x.platform, x.arch)
	}
	return nil
}

// check rejects unsafe entries and reports whether entry is a library to unpack.
func (x *nativesExtractor) check(file LibraryFile, entry *zip.File) (bool, error) {
	name := strings.TrimSuffix(entry.Name, "/")
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") {
		return false, errors.New("unsafe path")
	}
	mode := entry.Mode()
	if mode.Type()&^fs.ModeDir != 0 {
		return false, errors.New("links and special files are not allowed")
	}
	if entry.Flags&1 != 0 {
		return false, errors.New("encrypted entries are not allowed")
	}
	if mode.IsDir() {
		return false, nil
	}
	for _, prefix := range file.ExtractExclude {
		if strings.HasPrefix(name, prefix) {
			return false, nil
		}
	}
	// Signatures and manifests repeat across jars and are never loaded.
	if strings.HasPrefix(strings.ToUpper(name), "META-INF/") {
		return false, nil
	}

	key := strings.ToLower(name)
	system := ""
	switch {
	case strings.HasSuffix(key, ".dll"):
		system = "windows"
	case nativesSharedObject.MatchString(key):
		system = "linux"
	case strings.HasSuffix(key, ".dylib"), strings.HasSuffix(key, ".jnilib"):
		system = "osx"
	default:
		return false, nil
	}
	if system != x.platform {
		return false, fmt.Errorf("library is for %s, not %s", system, x.platform)
	}
	for _, segment := range strings.Split(name, "/") {
		if err := launcherLibCheckSegment(segment); err != nil {
			return false, err
		}
	}
	// Compare without case because Windows would store both as one file.
	if owner, taken := x.owners[key]; taken {
		return false, fmt.Errorf("already provided by %s", owner)
	}
	x.owners[key] = file.Name
	if entry.UncompressedSize64 > nativesMaxFile {
		return false, errors.New("file is too large")
	}
	return true, nil
}

// write unpacks one library. It returns false for a library of another
// architecture, since older jars carry 32-bit and 64-bit builds together.
func (x *nativesExtractor) write(ctx context.Context, entry *zip.File) (bool, error) {
	limit := min(x.left, nativesMaxFile)
	if entry.UncompressedSize64 > uint64(limit) {
		return false, errors.New("native libraries exceed the size limit")
	}
	input, err := entry.Open()
	if err != nil {
		return false, err
	}
	defer input.Close()
	// Do not trust the declared size. Reading to the end also checks the CRC.
	data, err := io.ReadAll(io.LimitReader(nativesReader{ctx, input}, limit+1))
	if err != nil {
		return false, err
	}
	if int64(len(data)) > limit {
		return false, errors.New("native libraries exceed the size limit")
	}
	x.left -= int64(len(data))

	arch, err := nativesArch(data, x.platform)
	if err != nil {
		return false, err
	}
	if arch != x.arch {
		return false, nil
	}
	if dir := path.Dir(entry.Name); dir != "." {
		if err := x.out.MkdirAll(dir, 0700); err != nil {
			return false, err
		}
	}
	f, err := x.out.OpenFile(entry.Name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, err
	}
	_, err = f.Write(data)
	return err == nil, errors.Join(err, f.Close())
}

// nativesArch reads the architecture from an ELF or PE header, and fails if data
// is not a shared library for platform. Unknown architectures return "".
func nativesArch(data []byte, platform string) (string, error) {
	little := binary.LittleEndian
	if platform == "windows" {
		invalid := errors.New("not a Windows library")
		if len(data) < 64 || string(data[:2]) != "MZ" {
			return "", invalid
		}
		// The PE signature and the COFF header after it take 24 bytes.
		offset := int64(little.Uint32(data[60:]))
		if offset > int64(len(data))-24 {
			return "", invalid
		}
		header := data[offset:]
		const isDLL = 0x2000
		if string(header[:4]) != "PE\x00\x00" || little.Uint16(header[22:])&isDLL == 0 {
			return "", invalid
		}
		switch little.Uint16(header[4:]) {
		case 0x14c:
			return "386", nil
		case 0x8664:
			return "amd64", nil
		case 0xaa64:
			return "arm64", nil
		}
		return "", nil
	}

	const sharedObject = 3
	if len(data) < 52 || string(data[:4]) != "\x7fELF" {
		return "", errors.New("not a Linux library")
	}
	class, order := data[4], data[5]
	if order != 1 { // big-endian
		return "", nil
	}
	if little.Uint16(data[16:]) != sharedObject {
		return "", errors.New("not a Linux library")
	}
	switch machine := little.Uint16(data[18:]); {
	case class == 1 && machine == 3:
		return "386", nil
	case class == 2 && machine == 62:
		return "amd64", nil
	case class == 2 && machine == 183:
		return "arm64", nil
	}
	return "", nil
}
