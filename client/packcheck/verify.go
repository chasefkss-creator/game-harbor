// Package packcheck reviews pinned Modrinth releases without installing or running them.
package packcheck

import (
	"gameharbor.local/pack-helper/internal/packverify"
	"net/http"
)

// Entry is a verified manifest record. Its download must still be checked against
// Size and Hashes by the installer before use.
type Entry = packverify.Entry

// ReviewInfo describes the original release and the normalized client archive.
// Digest pins the publisher's bytes, not the normalized Data.
type ReviewInfo struct {
	Title, Version, Fabric, Digest, Omissions string
	Data                                      []byte
	Files                                     []Entry
}

// Review accepts exactly 18 SHA-512 bytes from a host invitation. It validates
// the full publisher checksum before reading Fabric settings or normalizing the pack.
// The caller supplies an HTTP client with a suitable request timeout.
func Review(client *http.Client, project, release, game string, digestPrefix []byte) (*ReviewInfo, error) {
	title, p, e := packverify.CheckPrefix(client, project, release, game, digestPrefix)
	if e != nil {
		return nil, e
	}
	return &ReviewInfo{Title: title, Version: p.Version, Fabric: p.Fabric, Digest: p.Digest, Omissions: p.Omissions(), Data: p.Data, Files: p.Files}, nil
}
