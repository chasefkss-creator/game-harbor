package customsync

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"

	"gameharbor.local/pack-helper/packcheck"
)

// Client file identities are fixed-width and sorted. A bounded optional suffix
// carries only reviewed client switches.
// The SHA-1 is required by mrpack. Identity and file verification use SHA-512.
const recordSize = 64 + 20 + 4
const maxFiles = 500
const maxAutomatic = (maxFiles*recordSize + 2) / 3 * 4
const MaxManifest = maxAutomatic + 1 + maxManual + 4 + configBits // .c1. plus switches

var invalidManifest = errors.New("The shared mod list changed or is incomplete. Ask the host to scan again and send a new invite.")

func encode(entries []packcheck.Entry) string {
	raw := make([]byte, 0, len(entries)*recordSize)
	for _, f := range entries {
		h, _ := hex.DecodeString(f.Hashes.SHA512 + f.Hashes.SHA1)
		raw = append(raw, h...)
		raw = binary.BigEndian.AppendUint32(raw, uint32(f.Size))
	}
	return base64.RawStdEncoding.EncodeToString(raw)
}

// decode returns only the files with a Modrinth release.
func decode(game, loader, version, manifest string) ([]File, error) {
	files, _, err := decodeAll(game, loader, version, manifest)
	return files, err
}

func decodeAll(game, loader, version, manifest string) ([]File, []manualFile, error) {
	if len(manifest) > MaxManifest {
		return nil, nil, invalidManifest
	}
	mods, _, err := splitConfigs(manifest)
	if err != nil {
		return nil, nil, err
	}
	// Nothing before the dot means that every file is downloaded by hand.
	// Earlier services and guests reject that form.
	automatic, extra, found := strings.Cut(mods, ".")
	var files []File
	if !found || automatic != "" {
		files, err = decodeFiles(game, loader, version, automatic)
	} else if !packcheck.CustomLoader(game, loader, version) {
		err = invalidManifest
	}
	if err != nil || !found {
		return files, nil, err
	}
	manual, err := decodeManual(extra)
	if err != nil || len(files)+len(manual) > maxFiles {
		return nil, nil, invalidManifest
	}
	var total int64
	seen, projects := map[string]bool{}, map[int64]bool{}
	for _, f := range files {
		seen[f.SHA512] = true
		total += f.Size
	}
	for _, f := range manual {
		total += f.Size
		if seen[f.SHA512] || projects[f.project] || total > 1536<<20 {
			return nil, nil, invalidManifest
		}
		seen[f.SHA512], projects[f.project] = true, true
	}
	return files, manual, nil
}

func decodeFiles(game, loader, version, manifest string) ([]File, error) {
	if !packcheck.CustomLoader(game, loader, version) || len(manifest) == 0 || len(manifest) > maxAutomatic {
		return nil, invalidManifest
	}
	raw, err := base64.RawStdEncoding.Strict().DecodeString(manifest)
	if err != nil || len(raw)%recordSize != 0 || base64.RawStdEncoding.EncodeToString(raw) != manifest {
		return nil, invalidManifest
	}
	var total int64
	var files []File
	seen := map[string]bool{}
	for len(raw) > 0 {
		f := File{Name: fmt.Sprintf("Invited mod %d", len(files)+1), SHA512: hex.EncodeToString(raw[:64]), SHA1: hex.EncodeToString(raw[64:84]), Size: int64(binary.BigEndian.Uint32(raw[84:]))}
		total += f.Size
		if f.Size <= 0 || f.Size > 256<<20 || total > 1536<<20 || seen[f.SHA512] {
			return nil, invalidManifest
		}
		seen[f.SHA512] = true
		files = append(files, f)
		raw = raw[recordSize:]
	}
	return files, nil
}

// Loaders lists the families whose custom packs this build can check.
func Loaders() []string { return []string{"fabric", "forge", "neoforge", "quilt"} }

func Digest(game, fabric, manifest string) (string, error) {
	return DigestFor(game, "fabric", fabric, manifest)
}

// DigestFor binds the file list to one exact game, loader family and version.
// Fabric keeps its original form so existing invitations and receipts verify.
func DigestFor(game, loader, version, manifest string) (string, error) {
	if _, err := decode(game, loader, version, manifest); err != nil {
		return "", err
	}
	prefix := "Game Harbor custom Fabric v1\x00"
	if ManualDownloads(manifest) {
		prefix = "Game Harbor custom mods v3\x00" + loader + "\x00"
	} else if loader != "fabric" {
		prefix = "Game Harbor custom mods v2\x00" + loader + "\x00"
	}
	sum := sha512.Sum512([]byte(prefix + game + "\x00" + version + "\x00" + manifest))
	return hex.EncodeToString(sum[:]), nil
}

func Review(ctx context.Context, client *http.Client, game, fabric, manifest, digest string) (*packcheck.ReviewInfo, error) {
	return ReviewFor(ctx, client, game, "fabric", fabric, manifest, digest)
}

// ReviewFor independently resolves every file on the guest. An invitation
// cannot specify download URLs, installation paths, arbitrary overrides or commands.
func ReviewFor(ctx context.Context, client *http.Client, game, loader, version, manifest, digest string) (*packcheck.ReviewInfo, error) {
	if got, err := DigestFor(game, loader, version, manifest); err != nil || got != digest {
		return nil, invalidManifest
	}
	files, manual, _ := decodeAll(game, loader, version, manifest)
	mods, _, _ := splitConfigs(manifest)
	matches, err := Resolve(ctx, client, game, loader, files)
	if err != nil {
		return nil, err
	}
	p, err := assembleWith(game, loader, version, files, matches, manual)
	if err != nil {
		return nil, err
	}
	if p.Manifest != mods || p.ServerOnly != 0 {
		return nil, invalidManifest
	}
	label := map[string]string{"fabric": "Fabric", "forge": "Forge", "neoforge": "NeoForge", "quilt": "Quilt"}[loader]
	fabric := ""
	if loader == "fabric" {
		fabric = version
	}
	configs := ManifestConfigs(manifest)
	data, err := withClientConfigs(p.Archive, configs, matches)
	if err != nil {
		return nil, err
	}
	note := fmt.Sprintf("Includes %d client-optional mods.", p.Optional)
	if len(configs) == 0 {
		note += " No host settings are copied."
	}
	return &packcheck.ReviewInfo{Title: "Custom " + label + " pack", Version: game, Loader: loader, LoaderVersion: version, Fabric: fabric, Digest: digest, Data: data, Files: p.entries, Manual: manualReview(manual), Omissions: note}, nil
}

// Snapshot keeps directory metadata local. Polls can invalidate a shared
// inventory without hashing gigabytes again while the server is running.
type Snapshot struct {
	inventory string
	dir       string
	info      os.FileInfo
	list      *scanListing
}

func snapshot(ctx context.Context, dir string) (*Snapshot, error) {
	info := scanDirectory(dir)
	if info == nil {
		return nil, scanUnsafe
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, scanChanged
	}
	defer root.Close()
	if st, e := root.Stat("."); e != nil || !scanSame(info, st) {
		return nil, scanChanged
	}
	list, err := scanList(ctx, root)
	if err != nil {
		return nil, err
	}
	return &Snapshot{dir: dir, info: info, list: list}, nil
}
func (s *Snapshot) Current() bool {
	if s == nil {
		return false
	}
	now, err := snapshot(context.Background(), s.dir)
	if err != nil || !os.SameFile(s.info, now.info) || !slices.Equal(s.list.names, now.list.names) {
		return false
	}
	for name, st := range s.list.entries {
		if strings.HasSuffix(strings.ToLower(name), ".jar") && !scanSame(st, now.list.entries[name]) {
			return false
		}
	}
	return true
}

// Inventory covers every enabled mod, including those never sent to guests.
func inventory(files []File) string {
	h := sha512.New()
	for _, f := range files {
		fmt.Fprint(h, f.SHA512)
	}
	return hex.EncodeToString(h.Sum(nil))
}
func (s *Snapshot) Inventory() string { return s.inventory }

// Restore rechecks the actual bytes after the local companion restarts.
// Never send hashes to a provider or use a path from the saved record.
func Restore(ctx context.Context, dir, expected string) (*Snapshot, error) {
	s, err := snapshot(ctx, dir)
	if err != nil {
		return nil, err
	}
	files, err := Scan(ctx, dir)
	if err != nil {
		return nil, err
	}
	s.inventory = inventory(files)
	if s.inventory != expected || !s.Current() {
		return nil, scanChanged
	}
	return s, nil
}
