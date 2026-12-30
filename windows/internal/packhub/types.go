// Package packhub resolves provider releases into a common client-only plan.
package packhub

import (
	"context"
	"net/http"
)

type Client struct {
	HTTP      *http.Client
	Key       string // CurseForge only. Never serialize.
	Downloads string // absolute local folder, set by native host
}
type Pack struct{ ID, Name, Description, Author string }
type Version struct{ ID, Name, Game, Loader string }
type File struct {
	TechnicEntry  string // optional member of a Solder ZIP. Size and Hash describe the downloaded ZIP.
	Path          string // relative to minecraft/ (mods/a.jar etc)
	URL           string // HTTPS remote, or empty for inline/required local download
	Hash          string // lowercase hex SHA512, SHA256 or SHA1, or MD5 for legacy provider
	Size          int64  // 0 if not supplied
	Manual        string // author page URL when manual download required
	Optional      bool
	Group, Choice string
	Data          []byte // inline files only, nil if remote
}
type Plan struct {
	// SHA-512 of a verified Modrinth release archive, used to match pinned invitations.
	ReleaseDigest                          string
	Name, Game, Loader, LoaderVersion      string // loader lowercase vanilla,forge,neoforge,quilt,fabric
	Files                                  []File
	Warnings                               []string
	ManagedType, ManagedID, ManagedVersion string // optional Prism managed metadata
}
type Provider interface {
	Search(context.Context, string) ([]Pack, error)
	Versions(context.Context, string) ([]Version, error)
	Resolve(context.Context, string, string) (Plan, error)
}

// Shared helpers provided by core. HTTPS only, with a scoped Forge CDN redirect.
func (c Client) JSON(ctx context.Context, link string, dst any, hosts ...string) error {
	return c.json(ctx, link, dst, hosts...)
}
func (c Client) Bytes(ctx context.Context, link string, limit int64, hosts ...string) ([]byte, error) {
	return c.bytes(ctx, link, limit, hosts...)
}
