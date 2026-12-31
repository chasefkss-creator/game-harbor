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

// Custom packs accept only loader lines with a matching Prism profile. The
// families never share version numbers, and reviewed GH1 releases keep the
// narrower Game pattern. Quilt on 26.x stays out until it has been exercised.
var (
	customForge = regexp.MustCompile(`^47\.[0-9]\.[0-9]{1,3}$`)
	// 1.20.1 through 1.20.4 use the same Prism components as later releases.
	customEarly = regexp.MustCompile(`^1\.20\.[1-4]$`)
	// NeoForge 20.6.x and 21.N.x name their own Minecraft version. Betas and
	// build zero stay out.
	customNeoForge = regexp.MustCompile(`^(20\.6|21\.(?:0|[1-9][0-9]?))\.[1-9][0-9]{0,2}$`)
)

func CustomLoader(game, family, version string) bool {
	switch family {
	case "fabric":
		return (Game.MatchString(game) || customEarly.MatchString(game)) && Loader.MatchString(version)
	case "quilt":
		return (Game.MatchString(game) && strings.HasPrefix(game, "1.") || customEarly.MatchString(game)) && Loader.MatchString(version)
	case "forge":
		return game == "1.20.1" && customForge.MatchString(version)
	case "neoforge":
		m := customNeoForge.FindStringSubmatch(version)
		return m != nil && game == strings.TrimSuffix("1."+m[1], ".0")
	}
	return false
}

// DependencyKey is the loader's name in a Modrinth index.
func DependencyKey(family string) string {
	if family == "fabric" || family == "quilt" {
		return family + "-loader"
	}
	return family
}

// CustomDependencies reads the single exact loader named by a custom index.
func CustomDependencies(deps map[string]string) (game, family, version string, ok bool) {
	if len(deps) != 2 {
		return "", "", "", false
	}
	game = deps["minecraft"]
	for _, family = range []string{"fabric", "forge", "neoforge", "quilt"} {
		if version, ok = deps[DependencyKey(family)]; ok {
			return game, family, version, CustomLoader(game, family, version)
		}
	}
	return "", "", "", false
}

// CustomIndex never consults the reviewed releases or their exceptions.
func (c Invitation) CustomIndex(family string, raw []byte, info *Prepared, allowEmpty bool) ([]byte, error) {
	if !CustomLoader(c.Minecraft, family, c.LoaderVersion) {
		return nil, Mismatch
	}
	return c.index(releasePolicy{family: family}, raw, info, allowEmpty)
}

var magicBackup = regexp.MustCompile("^overrides/config/philips-ruins-common-configs-[1-5][.]toml[.]bak$")
