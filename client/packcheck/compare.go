package packcheck

import (
	"crypto/sha512"
	"fmt"
	"strings"

	"gameharbor.local/pack-helper/internal/packverify"
)

// LocalMagicFiles applies the same release-specific omissions as the guest
// installer. Never infer the exceptions from a filename or project name. Parse
// checks the full archive digest against the embedded Forge release policy.
func LocalMagicFiles(archive []byte) ([]Entry, string) {
	if len(archive) > 4<<20 {
		return nil, ""
	}
	code := fmt.Sprintf("GH1.DrK7FwQ7.rQYtNAVI.1.20.1.47.2.17.%x", sha512.Sum512(archive))
	c, err := packverify.Parse(code)
	if err != nil {
		return nil, ""
	}
	p, err := c.Normalize(archive)
	if err != nil || p.Loader != "forge" || len(p.Incompatible) == 0 {
		return nil, ""
	}
	return p.Files, "Game Harbor skips " + strings.Join(p.Incompatible, " and ") + " because this release requires Forge."
}
