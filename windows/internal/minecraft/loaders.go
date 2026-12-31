package minecraft

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// New loader support is release-specific. Neither the installer, JVM args nor
// the list of client-only exceptions may come from a remote pack or invite.
type loaderRelease struct {
	project, release, title, game, family, version, archive, installer, digest, library, skip string
}

var loaders = []loaderRelease{
	{"XwZZEnUI", "3GU7BA0G", "Crazy Craft 5.0 (Chaos Edition)", "1.16.5", "forge", "36.2.39",
		crazyDigest,
		"https://maven.minecraftforge.net/net/minecraftforge/forge/1.16.5-36.2.39/forge-1.16.5-36.2.39-installer.jar",
		"bc23bd0e0c6f17a7dfdddbea65f008c8126ad8f9bb84b9a47069a2ba8d02fccd",
		"net/minecraftforge/forge/1.16.5-36.2.39", ""},
	{"DrK7FwQ7", "rQYtNAVI", "Magic and rituals", "1.20.1", "forge", "47.2.17",
		"ea44acff66e5d113c014ab02f0dcdb9154faf6e788ab3ee32b713b83eec5d6b8d007dd839d170c6880bce8c84bf4fd7291e986bcaf2359ea3ab579bac86fc1e8",
		"https://maven.minecraftforge.net/net/minecraftforge/forge/1.20.1-47.2.17/forge-1.20.1-47.2.17-installer.jar",
		"4415a5cd98c6fd8b21ec2bcdeddba52fdba8e4989545770af7b2bd20544cd524",
		"net/minecraftforge/forge/1.20.1-47.2.17",
		"QdG47OkI fuuu3xnx k2ZPuTBm zV5r3pPn MPCX6s5C aC3cM3Vq p19vrgc2 2JAUNCL4 POQ2i9zu kawJN2LZ"},
	{"lO7bEBIc", "Mp1gCapq", "Iron's Magic", "1.21.1", "neoforge", "21.1.90",
		"995cb4ed266b2be8a399464a9997bc084acf71814d1e3e1eefb1b27f8ac9f3c969cea5e2c79510cd705574cd22bd2adaec6c5774326955309c337c6c7fd8110e",
		"https://maven.neoforged.net/releases/net/neoforged/neoforge/21.1.90/neoforge-21.1.90-installer.jar",
		"3e481801591ba03a23b5c84aaa51d913ae0f3b81f4b33e1d891caccfcbab0966",
		"net/neoforged/neoforge/21.1.90",
		"o6qsdrrQ PtjYWJkn AANobbMI NNAgCjsB 5ZwdcRci 51shyZVL YL57xq9U"},
}

func ReleaseTitle(project, release string) string {
	for _, r := range loaders {
		if r.project == project && r.release == release {
			return r.title
		}
	}
	return ""
}
func SupportsRelease(project, release string) bool { return ReleaseTitle(project, release) != "" }
func SupportsLoader(game, family string) bool {
	if family == "quilt" {
		return game == "1.21.1"
	}
	if family == "fabric" {
		_, ok := FindRelease(game)
		return ok && game != "1.20.1" && game != "1.16.5"
	}
	for _, r := range loaders {
		if r.game == game && r.family == family {
			return true
		}
	}
	return false
}
func (p Pack) Family() string {
	if p.LoaderFamily != "" {
		return p.LoaderFamily
	}
	if p.Loader != "" {
		return "fabric"
	}
	return "vanilla"
}
func (p Pack) loaderRelease() *loaderRelease {
	for i, r := range loaders {
		if r.game == p.Game && r.family == p.LoaderFamily && r.version == p.Loader {
			return &loaders[i]
		}
	}
	return nil
}
func (r *loaderRelease) omit(link string) bool {
	if r == nil {
		return false
	}
	for _, id := range strings.Fields(r.skip) {
		if strings.HasPrefix(link, "https://cdn.modrinth.com/data/"+id+"/") {
			return true
		}
	}
	return false
}
func (r *loaderRelease) verifyArchive(z io.ReaderAt, size int64) bool {
	return verifyArchiveDigest(z, size, r.archive)
}

func verifyArchiveDigest(z io.ReaderAt, size int64, digest string) bool {
	h := sha512.New()
	n, e := io.Copy(h, io.NewSectionReader(z, 0, size))
	return e == nil && n == size && hex.EncodeToString(h.Sum(nil)) == digest
}
func (r *loaderRelease) argPath() string {
	if r.game == "1.16.5" {
		return "forge-1.16.5-36.2.39.jar"
	}
	name := "unix_args.txt"
	if runtime.GOOS == "windows" {
		name = "win_args.txt"
	}
	return "libraries/" + r.library + "/" + name
}

// Fingerprint installer output, including the Java argument file. Refuse a
// partial install or changed class path instead of launching an unverified one.
func libraryIndex(dir string) ([]byte, error) {
	index := map[string]string{}
	err := filepath.WalkDir(filepath.Join(dir, "libraries"), func(file string, de os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if de.IsDir() {
			return nil
		}
		info, e := de.Info()
		if e != nil || !info.Mode().IsRegular() || info.Size() > 512<<20 || len(index) > 4096 {
			return errors.New("Unexpected loader library.")
		}
		rel, e := filepath.Rel(dir, file)
		if e != nil {
			return e
		}
		f, e := os.Open(file)
		if e != nil {
			return e
		}
		defer f.Close()
		h := sha256.New()
		n, e := io.Copy(h, io.LimitReader(f, info.Size()+1))
		if e != nil || n != info.Size() {
			return errors.New("Could not verify a loader library.")
		}
		index[filepath.ToSlash(rel)] = hex.EncodeToString(h.Sum(nil))
		return nil
	})
	if err != nil || len(index) < 2 {
		return nil, errors.New("Loader installation incomplete.")
	}
	return json.Marshal(index)
}

const legacyForgeProcessorLimit = "-XX:ActiveProcessorCount=3"

func (r *loaderRelease) install(ctx context.Context, dir, java string) error {
	const marker = "harbor-libraries.json"
	libs := filepath.Join(dir, "libraries")
	if _, e := os.Lstat(libs); !os.IsNotExist(e) {
		raw, err := libraryIndex(dir)
		check, readErr := os.ReadFile(filepath.Join(dir, marker))
		if err != nil || readErr != nil || string(check) != string(raw) || !regular(filepath.Join(dir, r.argPath())) ||
			r.game == "1.16.5" && !legacyJarsOK(dir) {
			return errors.New("This world's loader files changed. Close the server and move its libraries folder aside to reinstall them.")
		}
		return nil
	}
	tmp, e := os.MkdirTemp(dir, ".loader-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	if e = ensureArtifact(ctx, tmp, "installer.jar", r.installer, 32<<20, func(b []byte) bool { return fmt.Sprintf("%x", sha256.Sum256(b)) == r.digest }); e != nil {
		return fmt.Errorf("Could not download the verified %s installer. %w", r.family, e)
	}
	// Only the official installer runs. Never execute run.bat or scripts from a pack.
	args := []string{"-Djava.awt.headless=true"}
	if r.game == "1.16.5" {
		// Legacy Forge's post-processors use Java's temp directory directly.
		args = append(args, "-Djava.io.tmpdir="+tmp, "-Xmx1536M", legacyForgeProcessorLimit)
	}
	cmd := exec.CommandContext(ctx, java, append(args, "-jar", "installer.jar", "--installServer")...)
	isolateConsole(cmd)
	cmd.Dir = tmp
	cmd.WaitDelay = 5 * time.Second
	if r.game == "1.16.5" {
		if e = r.runLegacyInstaller(cmd, dir); e != nil {
			return e
		}
	} else if e = cmd.Run(); e != nil || !regular(filepath.Join(tmp, r.argPath())) {
		return fmt.Errorf("Could not set up %s %s. Check your internet connection and free space, then start again.", r.family, r.version)
	}
	if r.game == "1.16.5" {
		if e = prepareLegacyJars(ctx, tmp, dir); e != nil {
			return e
		}
	}
	index, e := libraryIndex(tmp)
	if e != nil {
		return e
	}
	if e = writeText(dir, marker, string(index)); e != nil {
		return e
	}
	return os.Rename(filepath.Join(tmp, "libraries"), libs)
}
func regular(path string) bool {
	info, e := os.Lstat(path)
	return e == nil && info.Mode().IsRegular() && info.Size() > 0
}
func stageLoaderMod(ctx context.Context, mods string, m Mod) error {
	name := m.SHA512[:32] + ".jar"
	return ensureArtifact(ctx, mods, name, m.URL, m.Size, func(b []byte) bool {
		return int64(len(b)) == m.Size && fmt.Sprintf("%x", sha512.Sum512(b)) == m.SHA512
	})
}
