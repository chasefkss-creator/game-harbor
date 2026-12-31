package social

import (
	"strings"
	"testing"
)

func TestDesktopInvite(t *testing.T) {
	const host = "abcdefghijklmnopqrstuvwxyz.play.boof.life"
	const prefix = "gameharbor://boof.life/play/#"
	const token = "234567abcdefghijklmnopqrst"
	for _, path := range []string{
		"v1/" + host + "/1.12.2/tekkit-2", "v1/" + host + "/1.12.2/hexxit-ii",
		"v2/" + host + "/1.12.2/hexxit-ii", "v2/" + host + "/1.21/vanilla",
		"v2/" + host + "/1.21.1/modded", "v3/" + host + "/1.21.1/" + token,
	} {
		uri := prefix + path
		want := "https://boof.life/play/#" + path
		if DesktopInvite(uri) != want {
			t.Errorf("rejected %s", path)
		}
		for _, bad := range []string{want, " " + uri, uri + "\n", uri + "?x", uri + "#x", uri + "/",
			strings.Replace(uri, "boof.life/", "boof.life.evil/", 1),
			strings.Replace(uri, "boof.life/", "user@boof.life/", 1),
			strings.Replace(uri, "boof.life/", "boof.life:443/", 1),
			strings.Replace(uri, "play/", "play/?x", 1),
			strings.Replace(uri, host, "localhost", 1),
			strings.Replace(uri, host, host+":25566", 1),
			strings.Replace(uri, host, strings.ToUpper(host), 1),
			strings.Replace(uri, ".play.", "%2eplay.", 1)} {
			if DesktopInvite(bad) != "" {
				t.Errorf("accepted %q", bad)
			}
		}
	}
	for _, path := range []string{"v1/" + host + "/1.12.2/modded", "v2/" + host + "/1.21.1/tekkit-2", "v3/" + host + "/1.21.1/" + token + "a", "v3/" + host + "/1.21.1/modded"} {
		if DesktopInvite(prefix+path) != "" {
			t.Errorf("accepted %q", path)
		}
	}
}
