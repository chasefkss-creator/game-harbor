// Package packcheck reviews pinned Modrinth releases without installing or running them.
package packcheck

import (
	"encoding/hex"
	"net/http"

	"gameharbor.local/pack-helper/internal/packverify"
)

var ManualImport = packverify.ManualImport

// Entry is a verified manifest record. Its download must still be checked against
// Size and Hashes by the installer before use.
type Entry = packverify.Entry

// ReviewInfo describes the original release and the normalized client archive.
// Digest pins the publisher's bytes, not the normalized Data.
type ReviewInfo struct {
	Title, Version, Loader, LoaderVersion, Fabric, Digest, Omissions string
	Data                                                             []byte
	Files                                                            []Entry
	// Manual files are never downloaded by an installer. A person gets each
	// one from its official page, and the exact bytes are checked afterwards.
	Manual []ManualFile
}

// ManualFile has no download URL. Page is only for a person to open.
type ManualFile struct {
	Entry         Entry
	Project, File int64
	Page          string
}

// Review accepts exactly 18 SHA-512 bytes from a host invitation. It validates
// the full publisher checksum before reading loader settings or normalizing the pack.
// The caller supplies an HTTP client with a suitable request timeout.
func Review(client *http.Client, project, release, game string, digestPrefix []byte) (*ReviewInfo, error) {
	title, p, e := packverify.CheckPrefix(client, project, release, game, digestPrefix)
	if e != nil {
		return nil, e
	}
	fabric := ""
	if p.Loader == "fabric" {
		fabric = p.LoaderVersion
	}
	return &ReviewInfo{Title: title, Version: p.Version, Loader: p.Loader, LoaderVersion: p.LoaderVersion, Fabric: fabric, Digest: p.Digest, Omissions: p.Omissions(), Data: p.Data, Files: p.Files}, nil
}

// InvitePin accepts a single canonical GH1 code for the room's Minecraft version.
// Only the checked public IDs and digest prefix go in the compact invitation.
func InvitePin(code, game string) (project, release string, prefix []byte) {
	c, e := packverify.Parse(code)
	if e != nil || c.Minecraft != game || code != "GH1."+c.Project+"."+c.Release+"."+c.Minecraft+"."+c.LoaderVersion+"."+c.Digest {
		return "", "", nil
	}
	digest, _ := hex.DecodeString(c.Digest)
	return c.Project, c.Release, digest[:18]
}
