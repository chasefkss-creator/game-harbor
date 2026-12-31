package packcheck

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"gameharbor.local/pack-helper/internal/packverify"
)

// CustomVersions reports whether Pack Helper can install this custom profile.
func CustomVersions(game, fabric string) bool {
	return CustomLoader(game, "fabric", fabric)
}

// CustomLoader checks the exact game, loader family and version of a custom pack.
func CustomLoader(game, loader, version string) bool {
	return packverify.CustomLoader(game, loader, version)
}

// CustomArchive is CustomArchiveFor with the original Fabric arguments.
func CustomArchive(game, fabric string, entries []Entry) ([]byte, string, error) {
	return CustomArchiveFor(game, "fabric", fabric, entries)
}

// CustomArchiveFor builds a references-only GH2 export with the same index policy
// as Pack Helper. Only client JARs belong here. Never include host overrides.
func CustomArchiveFor(game, loader, version string, entries []Entry) ([]byte, string, error) {
	if len(entries) == 0 {
		return nil, "", invalidArchive
	}
	return customArchive(game, loader, version, entries)
}

// ManualArchiveFor builds an index without downloads, for an invitation whose
// files are all supplied by hand. It has no GH2 code, because the archive alone
// would describe an incomplete pack.
func ManualArchiveFor(game, loader, version string) ([]byte, error) {
	raw, _, err := customArchive(game, loader, version, []Entry{})
	return raw, err
}

var invalidArchive = errors.New("The selected mods cannot be exported as a complete custom pack.")

func customArchive(game, loader, version string, entries []Entry) ([]byte, string, error) {
	invalid := invalidArchive
	if !CustomLoader(game, loader, version) || len(entries) > 500 {
		return nil, "", invalid
	}
	seen := map[string]bool{}
	var total int64
	for _, f := range entries {
		hash := f.Hashes.SHA512
		if !strings.HasPrefix(f.Path, "mods/") || !strings.HasSuffix(strings.ToLower(f.Path), ".jar") || f.Env["client"] != "required" || seen[hash] || hash != strings.ToLower(hash) || f.Size <= 0 || f.Size > packverify.MaxPack {
			return nil, "", invalid
		}
		seen[hash] = true
		total += f.Size
	}
	if total > 1536<<20 {
		return nil, "", invalid
	}
	m := packverify.Manifest{Format: 1, Game: "minecraft", Dependencies: map[string]string{"minecraft": game, packverify.DependencyKey(loader): version}, Files: entries}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, "", err
	}
	digest := sha512.Sum512(raw)
	c := packverify.Invitation{Project: "Custom", Release: hex.EncodeToString(digest[:8]), Minecraft: game, LoaderVersion: version}
	index, err := c.CustomIndex(loader, raw, new(packverify.Prepared), len(entries) == 0)
	if err != nil || len(index) > 2<<20 {
		return nil, "", invalid
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.Create("modrinth.index.json")
	if err != nil {
		return nil, "", err
	}
	if _, err = w.Write(index); err != nil {
		return nil, "", err
	}
	if err = z.Close(); err != nil {
		return nil, "", err
	}
	if buf.Len() > 1<<20 {
		return nil, "", invalid
	}
	sum := sha512.Sum512(buf.Bytes())
	return buf.Bytes(), "GH2." + hex.EncodeToString(sum[:]), nil
}
