package minecraft

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	HostingPackLimit = 64 << 20
	crazySize        = 193377042
	crazyDigest      = "584867784e6f011d58b6857996e6e434a5aa06a586f2283fe5e82626c354dcc8df64b7149917f03819aab59a833c13303240e57c0bdb2cc90df219ad5c4a35d1"
	crazyCode        = "GH1.XwZZEnUI.3GU7BA0G.1.16.5.36.2.39." + crazyDigest
	crazyURL         = "https://cdn.modrinth.com/data/XwZZEnUI/versions/3GU7BA0G/Crazy%20Craft%205.0%20%28Chaos%20Edition%29.mrpack"
	embedded         = "harbor-embedded:"
)

func PackLimit(project, version string) int64 {
	if project == "XwZZEnUI" && version == "3GU7BA0G" {
		return crazySize
	}
	return HostingPackLimit
}

var crazyCDN = regexp.MustCompile("^https://cdn[.]modrinth[.]com/data/[A-Za-z0-9]{8}/versions/[A-Za-z0-9._+-]{1,100}/[A-Za-z0-9._+%()-]+[.]jar$")

func embeddedMod(name string) bool {
	base, ok := strings.CutPrefix(name, "overrides/mods/")
	return ok && !strings.Contains(base, "/") && strings.HasSuffix(base, ".jar") && safePackPath(name)
}

func appendCrazyMods(p *Pack, z *zip.Reader) error {
	count := 0
	for _, f := range z.File {
		if !embeddedMod(f.Name) {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		hash := sha512.New()
		n, err := io.Copy(hash, io.LimitReader(in, (256<<20)+1))
		in.Close()
		if err != nil || n != int64(f.UncompressedSize64) || n <= 0 || n > 256<<20 {
			return errors.New("An embedded Crazy Craft mod failed verification.")
		}
		p.Mods = append(p.Mods, Mod{URL: embedded + f.Name, SHA512: hex.EncodeToString(hash.Sum(nil)), Size: n})
		count++
	}
	if count != 54 {
		return errors.New("The reviewed Crazy Craft archive must contain 54 embedded mods.")
	}
	return nil
}

func prepareCrazyArchive(ctx context.Context, dir string, p Pack) (*zip.ReadCloser, error) {
	const name = "crazy-craft.mrpack"
	if err := prepareArtifactFile(ctx, dir, name, "Modrinth", artifact{crazyURL, crazyDigest, crazySize}, downloader); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, name)
	pin, err := Import(file)
	if err != nil || pin.SyncCode != p.SyncCode || !slices.Equal(pin.Mods, p.Mods) {
		return nil, errors.New("The saved Crazy Craft mod list changed. Prepare the exact Modrinth release again.")
	}
	return zip.OpenReader(file)
}

func stageEmbeddedMod(mods string, m Mod, files []*zip.File) error {
	name := m.SHA512[:32] + ".jar"
	want := artifact{digest: m.SHA512, size: m.Size}
	dest := filepath.Join(mods, name)
	if checkFile(dest, want) {
		return nil
	}
	if info, err := os.Lstat(dest); err == nil && !info.Mode().IsRegular() {
		return errors.New("The cached Crazy Craft mod must be a regular file.")
	}
	for _, f := range files {
		if f.Name != strings.TrimPrefix(m.URL, embedded) {
			continue
		}
		b, err := readMember(f, m.Size)
		if err != nil || int64(len(b)) != m.Size || fmt.Sprintf("%x", sha512.Sum512(b)) != m.SHA512 {
			return errors.New("An embedded Crazy Craft mod failed verification.")
		}
		return writeText(mods, name, string(b))
	}
	return errors.New("An embedded Crazy Craft mod is missing.")
}

var legacyJars = map[string]artifact{
	"forge-1.16.5-36.2.39.jar":    {digest: "65b8005bb286ea126edf6d97bf6bd54a5750428be7a605089265b8c6b3e766c5", size: 212574},
	"minecraft_server.1.16.5.jar": {digest: "58f329c7d2696526f948470aa6fd0b45545039b64cb75015e64c12194b373da6", size: 37962360},
}

var legacyLogging = map[string]string{
	"log4j-api":  "601f1c52f6a0faf547917a70f488f7207cd18f201f3592b267bea42da7424a54",
	"log4j-core": "743a2167087f215799e6db0473c2360a1cd9660392215f440ea7d599676970c8",
}

func (r *loaderRelease) runLegacyInstaller(cmd *exec.Cmd, world string) error {
	log, err := os.CreateTemp(cmd.Dir, "forge-console-*.log")
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = log, log
	err = cmd.Run()
	closeErr := log.Close()
	if err == nil && closeErr == nil && regular(filepath.Join(cmd.Dir, r.argPath())) {
		return nil
	}
	const name = "forge-installer.log"
	if os.Rename(log.Name(), filepath.Join(world, name)) == nil {
		return errors.New("Could not set up Forge 36.2.39. See forge-installer.log in this world’s folder.")
	}
	return errors.New("Could not set up Forge 36.2.39. Check the connection and available disk space.")
}

func legacyLogPath(dir, name string) string {
	return filepath.Join(dir, "libraries", "org", "apache", "logging", "log4j", name, "2.15.0")
}

func legacyJarsOK(dir string) bool {
	for name, expected := range legacyJars {
		if !checkFile(filepath.Join(dir, name), expected) {
			return false
		}
	}
	for name, digest := range legacyLogging {
		file := filepath.Join(legacyLogPath(dir, name), name+"-2.15.0.jar")
		st, err := os.Lstat(file)
		if err != nil || st.Size() > 4<<20 || !checkFile(file, artifact{digest: digest, size: st.Size()}) {
			return false
		}
	}
	return true
}

func prepareLegacyLogging(ctx context.Context, source string) error {
	// Forge 36 resolves these libraries through its launcher's fixed manifest.
	for name, digest := range legacyLogging {
		link := "https://repo.maven.apache.org/maven2/org/apache/logging/log4j/" + name + "/2.25.6/" + name + "-2.25.6.jar"
		if err := ensureArtifact(ctx, legacyLogPath(source, name), name+"-2.15.0.jar", link, 4<<20,
			func(b []byte) bool { return fmt.Sprintf("%x", sha256.Sum256(b)) == digest }); err != nil {
			return fmt.Errorf("Could not verify the updated Forge logging libraries: %w", err)
		}
	}
	return nil
}
func prepareLegacyJars(ctx context.Context, source, dest string) error {
	if err := prepareLegacyLogging(ctx, source); err != nil {
		return err
	}
	if !legacyJarsOK(source) {
		return errors.New("The legacy Forge launcher or Minecraft server failed verification.")
	}
	for name := range legacyJars {
		if err := os.Rename(filepath.Join(source, name), filepath.Join(dest, name)); err != nil {
			return err
		}
	}
	return nil
}
