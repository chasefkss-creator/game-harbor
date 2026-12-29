package packverify

import (
	"regexp"
	"strings"
)

// These numeric GH1 loader versions belong to specific reviewed archives.
// Keep their exceptions out of Fabric and custom (GH2) imports.
type releasePolicy struct {
	family, game, version, digest string
}

var reviewed = map[string]releasePolicy{
	"XwZZEnUI/3GU7BA0G": {"forge", "1.16.5", "36.2.39", "584867784e6f011d58b6857996e6e434a5aa06a586f2283fe5e82626c354dcc8df64b7149917f03819aab59a833c13303240e57c0bdb2cc90df219ad5c4a35d1"},
	"DrK7FwQ7/rQYtNAVI": {"forge", "1.20.1", "47.2.17", "ea44acff66e5d113c014ab02f0dcdb9154faf6e788ab3ee32b713b83eec5d6b8d007dd839d170c6880bce8c84bf4fd7291e986bcaf2359ea3ab579bac86fc1e8"},
	"lO7bEBIc/Mp1gCapq": {"neoforge", "1.21.1", "21.1.90", "995cb4ed266b2be8a399464a9997bc084acf71814d1e3e1eefb1b27f8ac9f3c969cea5e2c79510cd705574cd22bd2adaec6c5774326955309c337c6c7fd8110e"},
}

func (c Invitation) policy() (releasePolicy, bool) {
	if p, ok := reviewed[c.Project+"/"+c.Release]; ok {
		return p, c.Minecraft == p.game && (c.LoaderVersion == "" || c.LoaderVersion == p.version) && strings.HasPrefix(p.digest, c.Digest)
	}
	return releasePolicy{family: "fabric"}, Game.MatchString(c.Minecraft) && (c.LoaderVersion == "" || Loader.MatchString(c.LoaderVersion))
}

var magicBackup = regexp.MustCompile("^overrides/config/philips-ruins-common-configs-[1-5][.]toml[.]bak$")
