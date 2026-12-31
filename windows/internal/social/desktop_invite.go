package social

import (
	"regexp"
	"strings"
)

// The desktop protocol only changes the scheme of a public play link.
// Check the raw input before any URL decoding, trimming or host normalization.
var addressInvite = regexp.MustCompile(`^https://boof\.life/play/#(?:v[12]/[a-z2-7]{26}\.play\.boof\.life/1\.12\.2/(?:tekkit-2|hexxit-ii)|v2/[a-z2-7]{26}\.play\.boof\.life/[0-9]{1,3}(?:\.[0-9]{1,3}){1,2}/(?:vanilla|modded))$`)

// DesktopInvite returns a canonical link for local review, or "" on rejection.
// Receiving a URL never redeems a guest token.
func DesktopInvite(uri string) string {
	rest, ok := strings.CutPrefix(uri, "gameharbor:")
	if !ok || len(uri) > 160 {
		return ""
	}
	link := "https:" + rest
	if !addressInvite.MatchString(link) && !guestLinkFormat.MatchString(link) {
		return ""
	}
	return link
}
