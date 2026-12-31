package social

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"gameharbor.local/pack-helper/packcheck"
)

var invalidPack = errors.New("The checked client pack is incomplete or contains unsafe paths. Review the invitation again.")

var packHashFormat = regexp.MustCompile("^[0-9a-f]{128}$")
var packIDSuffix = regexp.MustCompile("^[A-Z2-7]{26,64}$")

type packFile struct {
	data   []byte
	remote *packcheck.Entry
	manual bool // a person supplies these bytes, never the installer
}

type packPlan map[string]packFile

func prismLabel(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" .+-_()", r) {
			return r
		}
		return ' '
	}, s)
	label := []rune(strings.Join(strings.Fields(s), " "))
	return string(label[:min(len(label), 90)])
}

func packSettingsPath(name string) bool {
	// Review has already applied the publisher policy. Also restrict destinations
	// here, so a config can never overwrite a launcher file or a mod.
	if !fs.ValidPath(name) || !filepath.IsLocal(name) || strings.ContainsAny(name, "\\:\x00") {
		return false
	}
	lower := strings.ToLower(name)
	for _, part := range strings.Split(lower, "/") {
		if strings.Trim(part, " .") != part || part == "scripts" || part == "hooks" {
			return false
		}
	}
	switch lower {
	case "options.txt", "optionsof.txt", "optionsshaders.txt", "data/fabric_default_resource_packs.json", "data/serilum/cache/config/mod_toggles.json", "config/punchy_moves/tutorial_seen_v1":
		return true
	}
	if strings.HasPrefix(lower, "shaderpacks/") {
		return strings.Count(lower, "/") == 1 && strings.HasSuffix(lower, ".zip.txt")
	}
	return strings.HasPrefix(lower, "config/") && slices.Contains([]string{".json", ".json5", ".jsonc", ".properties", ".toml", ".conf", ".cfg", ".ini", ".yml", ".yaml", ".txt"}, path.Ext(lower))
}

func planClientPack(game string, info *packcheck.ReviewInfo) (packPlan, error) {
	if info == nil || len(info.Files)+len(info.Manual) == 0 || len(info.Files) > 1500 || len(info.Data) > 32<<20 || !packHashFormat.MatchString(info.Digest) {
		return nil, invalidPack
	}
	z, err := zip.NewReader(bytes.NewReader(info.Data), int64(len(info.Data)))
	if err != nil || len(z.File) > 2000 {
		return nil, invalidPack
	}
	var key, uid string
	version := info.LoaderVersion
	switch info.Loader {
	case "fabric":
		key, uid = "fabric-loader", "net.fabricmc.fabric-loader"
	case "forge":
		key, uid = "forge", "net.minecraftforge"
	case "neoforge":
		key, uid = "neoforge", "net.neoforged"
	case "quilt":
		key, uid = "quilt-loader", "org.quiltmc.quilt-loader"
	default:
		return nil, invalidPack
	}
	files := packPlan{}
	seen := map[string]bool{}
	indexed := false
	var expanded uint64
	for _, f := range z.File {
		entryKey := strings.ToLower(f.Name)
		if seen[entryKey] || !f.Mode().IsRegular() || f.UncompressedSize64 > 8<<20 {
			return nil, invalidPack
		}
		seen[entryKey] = true
		expanded += f.UncompressedSize64
		if expanded > 24<<20 {
			return nil, invalidPack
		}
		r, e := f.Open()
		if e != nil {
			return nil, invalidPack
		}
		b, e := io.ReadAll(io.LimitReader(r, int64(f.UncompressedSize64)+1))
		r.Close()
		if e != nil || uint64(len(b)) != f.UncompressedSize64 || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return nil, invalidPack
		}
		if f.Name == "modrinth.index.json" {
			var m struct {
				Dependencies map[string]string
				Files        []packcheck.Entry
			}
			if json.Unmarshal(b, &m) != nil || game == "" || version == "" || len(m.Dependencies) != 2 || m.Dependencies["minecraft"] != game || m.Dependencies[key] != version || len(info.Files)+len(m.Files) != 0 && !reflect.DeepEqual(info.Files, m.Files) {
				return nil, invalidPack
			}
			indexed = true
			continue
		}
		prefix, name, _ := strings.Cut(f.Name, "/")
		if (prefix != "overrides" && prefix != "client-overrides") || !packSettingsPath(name) || len(b) > 2<<20 {
			return nil, invalidPack
		}
		dest := "minecraft/" + name
		if seen[strings.ToLower(dest)] {
			return nil, invalidPack
		}
		seen[strings.ToLower(dest)] = true
		// The optional Forge splash window can stall GLFW on XWayland before
		// Minecraft opens its own window. Scope the workaround to fresh profiles.
		if runtime.GOOS == "linux" && info.Loader == "forge" && name == "config/fml.toml" {
			b = bytes.Replace(b, []byte("earlyWindowControl = true"), []byte("earlyWindowControl = false"), 1)
		}
		files[dest] = packFile{data: b}
	}
	if !indexed {
		return nil, invalidPack
	}
	var size int64
	for i := range info.Files {
		f := &info.Files[i]
		if f.Env["client"] == "optional" || f.Env["client"] == "unsupported" {
			continue
		}
		if !fs.ValidPath(f.Path) || !filepath.IsLocal(f.Path) || strings.ContainsAny(f.Path, "\\:\x00") || strings.Count(f.Path, "/") != 1 || len(f.Downloads) != 1 || f.Size <= 0 || f.Size > 256<<20 {
			return nil, invalidPack
		}
		name := strings.ToLower(f.Path)
		target := strings.TrimSuffix(name, ".disabled")
		if !(strings.HasPrefix(name, "mods/") && strings.HasSuffix(target, ".jar") || (strings.HasPrefix(name, "shaderpacks/") || strings.HasPrefix(name, "resourcepacks/")) && strings.HasSuffix(name, ".zip")) || seen[target] {
			return nil, invalidPack
		}
		seen[target] = true
		u, e := url.Parse(f.Downloads[0])
		if e != nil || u.Scheme != "https" || u.Host != "cdn.modrinth.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(u.Path, "/data/") || !fs.ValidPath(strings.TrimPrefix(u.Path, "/")) {
			return nil, invalidPack
		}
		size += f.Size
		if size > 2<<30 {
			return nil, invalidPack
		}
		files["minecraft/"+f.Path] = packFile{remote: f}
	}
	for i := range info.Manual {
		f := &info.Manual[i].Entry
		name := strings.ToLower(f.Path)
		size += f.Size
		if !fs.ValidPath(f.Path) || !filepath.IsLocal(f.Path) || strings.ContainsAny(f.Path, "\\:\x00") || strings.Count(f.Path, "/") != 1 || !strings.HasPrefix(name, "mods/") || !strings.HasSuffix(name, ".jar") ||
			len(f.Downloads) != 0 || seen[name] || f.Size <= 0 || f.Size > 256<<20 || size > 2<<30 || !packHashFormat.MatchString(f.Hashes.SHA512) {
			return nil, invalidPack
		}
		seen[name] = true
		files["minecraft/"+f.Path] = packFile{remote: f, manual: true}
	}
	components := []map[string]string{{"uid": "net.minecraft", "version": game}, {"uid": uid, "version": version}}
	mmc, _ := json.Marshal(map[string]any{"formatVersion": 1, "components": components})
	files["mmc-pack.json"] = packFile{data: mmc}
	cfg := "[General]\nConfigVersion=1.3\nInstanceType=OneSix\nOverrideCommands=true\nPreLaunchCommand=\nPostExitCommand=\nWrapperCommand=\nname=Game Harbor - " + prismLabel(info.Title) + " " + prismLabel(info.Version) + "\n"
	files["instance.cfg"] = packFile{data: []byte(cfg)}
	files["harbor.sha512"] = packFile{data: []byte(info.Digest)}
	return files, nil
}

// The normalized manifest, never the candidate instance, supplies both hashes.
func verifyPackStream(ctx context.Context, e *packcheck.Entry, src io.Reader, dst io.Writer) error {
	a, b := sha1.New(), sha512.New()
	writer := io.MultiWriter(dst, a, b)
	src = io.LimitReader(src, e.Size+1)
	var size int64
	buf := make([]byte, min(e.Size+1, 128<<10))
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := src.Read(buf)
		if n > 0 {
			if _, we := writer.Write(buf[:n]); we != nil {
				return we
			}
			size += int64(n)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if size != e.Size || !strings.EqualFold(hex.EncodeToString(a.Sum(nil)), e.Hashes.SHA1) || !strings.EqualFold(hex.EncodeToString(b.Sum(nil)), e.Hashes.SHA512) {
		return errors.New("The file does not match the size or checksums published on Modrinth.")
	}
	return nil
}

func copyPackLocal(ctx context.Context, root *os.Root, name string, e *packcheck.Entry, dst io.Writer) bool {
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		st, err := root.Lstat(dir)
		if err != nil || !st.IsDir() {
			return false
		}
	}
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() != e.Size {
		return false
	}
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	return verifyPackStream(ctx, e, f, dst) == nil
}

// Prism records the resolved managed runtime after launching. An arbitrary
// JavaPath, executable symlink or custom runtime must never be inherited.
func managedPrismHome() string {
	if runtime.GOOS == "windows" {
		base, e := os.UserConfigDir()
		if e != nil {
			return ""
		}
		return filepath.Join(base, "PrismLauncher")
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, e := os.UserHomeDir()
		if e != nil {
			return ""
		}
		base = filepath.Join(home, ".local", "share")
	}
	if !filepath.IsAbs(base) {
		return ""
	}
	return filepath.Join(base, "PrismLauncher")
}

var managedRuntime = regexp.MustCompile("^java-runtime-[a-z]+$")

func managedPackJava(raw string) bool {
	base := filepath.Join(managedPrismHome(), "java")
	if !filepath.IsAbs(base) {
		return false
	}
	exe := "java"
	if runtime.GOOS == "windows" {
		exe = "java.exe"
		if filepath.Base(filepath.FromSlash(raw)) == "javaw.exe" {
			exe = "javaw.exe"
		}
		raw = strings.ReplaceAll(raw, "\\\\", "\\")
	}
	version := filepath.Base(filepath.Dir(filepath.Dir(filepath.FromSlash(raw))))
	if managedRuntime.MatchString(version) || version == "jre-legacy" {
		expected := filepath.Join(base, version, "bin", exe)
		if filepath.FromSlash(raw) != expected {
			return false
		}
		resolved, e := filepath.EvalSymlinks(expected)
		st, err := os.Stat(expected)
		return e == nil && err == nil && resolved == expected && st.Mode().IsRegular()
	}
	return false
}

// Prism caches these facts after probing Java. They describe the runtime but
// never select it. JavaPath is still checked separately by managedPackJava.
var packJavaFacts = map[string]*regexp.Regexp{
	"JavaArchitecture":     regexp.MustCompile("^(32|64)$"),
	"JavaRealArchitecture": regexp.MustCompile("^(amd64|x86_64|x86|i386|i686|aarch64|arm64)$"),
	"JavaSignature":        regexp.MustCompile("^[0-9a-f]{40}$"),
	"JavaVendor":           runtimeFact,
	"JavaVersion":          regexp.MustCompile("^[0-9]{1,3}([._+-][0-9A-Za-z]{1,16}){0,8}$"),
}

// Only benign UI, play counters, Java probe facts and inactive Prism defaults are accepted.
func defaultPackField(k, v string) bool {
	if format := packJavaFacts[k]; format != nil {
		return format.MatchString(v)
	}
	switch k {
	case "lastLaunchTime", "lastTimePlayed", "totalTimePlayed", "lastLaunchTimestamp", "MaxMemAlloc", "MinMemAlloc", "PermGen", "MinecraftWinHeight", "MinecraftWinWidth":
		return len(v) > 0 && len(v) <= 20 && strings.Trim(v, "0123456789") == ""
	case "uuid":
		return len(v) <= 38 && strings.Trim(v, "0123456789abcdefABCDEF-{}") == ""
	case "JavaPath":
		return v == "" || managedPackJava(v)
	case "CustomGLFWPath", "CustomOpenALPath", "CustomSDLPath", "ExportAuthor", "ExportName", "ExportSummary", "GlobalDataPacksPath", "InstanceAccountId", "JoinServerOnLaunchAddress", "JoinWorldOnLaunch", "JvmArgs", "ManagedPackID", "ManagedPackName", "ManagedPackType", "ManagedPackURL", "ManagedPackVersionID", "ManagedPackVersionName", "PreLoadCommand", "Profiler", "notes", "shortcuts":
		return v == ""
	case "Env":
		return v == "{}"
	case "linkedInstances", "ModDownloadLoaders":
		return v == "[]"
	case "iconKey":
		return v == "default"
	case "UseLatestMinecraftVersionType":
		return v == "release"
	case "ExportVersion":
		return v == "1.0.0"
	case "OverrideMemory", "OverrideJavaLocation", "AutoCloseConsole", "CloseAfterLaunch", "CountGameTime", "ExportOptionalFiles", "LaunchMaximized", "LogPrePostOutput", "LowMemWarning", "QuitAfterGameStop", "RecordGameTime", "ShowConsole", "ShowConsoleOnError", "ShowGameTime":
		return v == "true" || v == "false"
	case "AutomaticJava":
		return v == "true"
	case "EnableFeralGamemode", "EnableMangoHud", "GlobalDataPacksEnabled", "IgnoreJavaCompatibility", "JoinServerOnLaunch", "ManagedPack", "OnlineFixes", "OverrideConsole", "OverrideEnv", "OverrideGameTime", "OverrideJavaArgs", "OverrideLegacySettings", "OverrideMiscellaneous", "OverrideModDownloadLoaders", "OverrideNativeWorkarounds", "OverridePerformance", "OverrideWindow", "UseAccountForInstance", "UseDiscreteGpu", "UseLatestMinecraftVersion", "UseNativeGLFW", "UseNativeOpenAL", "UseNativeSDL", "UseZink":
		return v == "false"
	}
	return false
}

func samePackComponents(got, want []byte) bool {
	var actual, base map[string]any
	if json.Unmarshal(got, &actual) != nil || json.Unmarshal(want, &base) != nil {
		return false
	}
	parts, _ := actual["components"].([]any)
	if len(parts) < 2 || len(parts) > 4 {
		return false
	}
	expected, ok := base["components"].([]any)
	if !ok || len(expected) != 2 {
		return false
	}
	var game, lwjgl string
	for _, part := range parts {
		c, ok := part.(map[string]any)
		if !ok {
			return false
		}
		version, ok := c["version"].(string)
		if !ok {
			return false
		}
		if cached, exists := c["cachedVersion"]; exists && cached != version {
			return false
		}
		if raw, present := c["cachedRequires"]; present {
			deps, ok := raw.([]any)
			if !ok || len(deps) > 1 {
				return false
			}
			for _, row := range deps {
				dep, _ := row.(map[string]any)
				switch c["uid"] {
				case "net.minecraft":
					if dep["uid"] != "org.lwjgl3" {
						return false
					}
				case "net.fabricmc.intermediary":
					if dep["uid"] != "net.minecraft" || dep["equals"] != version {
						return false
					}
				case "net.minecraftforge", "net.neoforged":
					if dep["uid"] != "net.minecraft" || dep["equals"] != game {
						return false
					}
				case "net.fabricmc.fabric-loader", "org.quiltmc.quilt-loader":
					if dep["uid"] != "net.fabricmc.intermediary" {
						return false
					}
				default:
					return false
				}
			}
		}
		if c["uid"] == "net.minecraft" {
			game = version
			requires, _ := c["cachedRequires"].([]any)
			for _, dep := range requires {
				row, _ := dep.(map[string]any)
				if row["uid"] == "org.lwjgl3" {
					lwjgl, _ = row["suggests"].(string)
				}
			}
		}
		for _, k := range []string{"cachedName", "cachedVersion", "cachedRequires", "cachedVolatile", "cachedConflicts", "cachedOrder", "cachedImportant"} {
			delete(c, k)
		}
	}
	if len(parts) > 2 {
		loader := expected[1].(map[string]any)["uid"]
		if (loader == "net.fabricmc.fabric-loader" || loader == "org.quiltmc.quilt-loader") != (len(parts) == 4) {
			return false
		}
		if !lwjglVersion.MatchString(lwjgl) {
			return false
		}
		rebuilt := []any{
			map[string]any{"uid": "org.lwjgl3", "version": lwjgl, "dependencyOnly": true}, expected[0],
		}

		if len(parts) == 4 {
			rebuilt = append(rebuilt, map[string]any{"uid": "net.fabricmc.intermediary", "version": game, "dependencyOnly": true})
		}
		base["components"] = append(rebuilt, expected[1])
	}
	return reflect.DeepEqual(actual, base)
}

var lwjglVersion = regexp.MustCompile("^3[.][0-9]{1,2}[.][0-9]{1,2}(-mojang)?$")

func samePackMetadata(name string, got, want []byte) bool {
	if bytes.Equal(got, want) {
		return true
	}
	if name == "mmc-pack.json" {
		return samePackComponents(got, want)
	}
	if name != "instance.cfg" {
		return false
	}
	expected := map[string]string{}
	for _, line := range strings.Split(string(want), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			expected[k] = v
		}
	}
	fields := map[string]string{}
	lines := strings.Split(strings.ReplaceAll(string(got), "\r\n", "\n"), "\n")
	if lines[0] != "[General]" {
		return false
	}
	for _, line := range lines[1:] {
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if _, duplicate := fields[k]; duplicate || !ok {
			return false
		}
		fields[k] = v
		if val, exists := expected[k]; exists {
			if v != val {
				return false
			}
			delete(expected, k)
		} else if !defaultPackField(k, v) {
			return false
		}
	}
	if fields["OverrideMemory"] == "true" && ReviewMemory(fields) == nil {
		return false
	}
	if fields["OverrideJavaLocation"] == "true" && (fields["JavaPath"] == "" || fields["AutomaticJava"] != "true") {
		return false
	}
	return len(expected) == 0
}

// Processed Fabric JARs must be byte copies of nested dependencies in the
// verified mods, or of the bundled MixinExtras in the matching Fabric loader.
func cacheDigest(r io.Reader, n int64) string {
	h := sha512.New()
	if size, e := io.Copy(h, io.LimitReader(r, n+1)); e != nil || size != n {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func verifyPackCache(ctx context.Context, root *os.Root, plan packPlan, cache map[string]bool) bool {
	if len(cache) == 0 {
		return true
	}
	budget := int64(512 << 20)
	// Some mod libraries themselves bundle dependencies and native files.
	// Match extracted bytes against already verified inputs, with one shared
	// expansion budget for the entire tree, never extract or run nested code.
	var embedded func(io.ReaderAt, int64, int) bool
	embedded = func(src io.ReaderAt, size int64, depth int) bool {
		z, e := zip.NewReader(src, size)
		if e != nil {
			return false
		}
		for _, item := range z.File {
			if len(cache) == 0 {
				return true
			}
			jar := strings.HasSuffix(item.Name, ".jar")
			if !jar && path.Base(item.Name) != "gpu-detect-jni.dll" {
				continue
			}
			if ctx.Err() != nil || item.UncompressedSize64 > uint64(budget) {
				return false
			}
			n := int64(item.UncompressedSize64)
			budget -= n
			r, err := item.Open()
			if err != nil {
				return false
			}
			nested := jar && depth < 4 && n <= 64<<20
			var buf bytes.Buffer
			var reader io.Reader = r
			if nested {
				reader = io.TeeReader(r, &buf)
			}
			digest := cacheDigest(reader, n)
			r.Close()
			if digest == "" {
				return false
			}
			delete(cache, digest)
			if nested && len(cache) != 0 && !embedded(bytes.NewReader(buf.Bytes()), n, depth+1) {
				return false
			}
		}
		return true
	}
	checkJar := func(src *os.File, size int64) bool {
		defer src.Close()
		return embedded(src, size, 0)
	}
	for name, f := range plan {
		if len(cache) == 0 {
			return true
		}
		if f.remote == nil || !strings.HasPrefix(name, "minecraft/mods/") || !strings.HasSuffix(name, ".jar") {
			continue
		}
		delete(cache, strings.ToLower(f.remote.Hashes.SHA512))
		src, e := root.Open(name)
		if e != nil || !checkJar(src, f.remote.Size) {
			return false
		}
	}
	if len(cache) == 0 {
		return true
	}
	// Use the same launcher-managed loader Prism will run. Never search an
	// instance directory for libraries or let an instance select the version.
	var mmc struct {
		Components []struct{ UID, Version string }
	}
	if json.Unmarshal(plan["mmc-pack.json"].data, &mmc) != nil || len(mmc.Components) != 2 || mmc.Components[1].UID != "net.fabricmc.fabric-loader" {
		return false
	}
	loader := mmc.Components[1].Version
	if !regexp.MustCompile("^0[.][0-9]{1,3}[.][0-9]{1,3}$").MatchString(loader) {
		return false
	}
	file := filepath.Join(managedPrismHome(), "libraries", "net", "fabricmc", "fabric-loader", loader, "fabric-loader-"+loader+".jar")
	if !filepath.IsAbs(file) {
		return false
	}
	st, e := os.Lstat(file)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 32<<20 {
		return false
	}
	src, e := os.Open(file)
	return e == nil && checkJar(src, st.Size()) && len(cache) == 0
}

var crashCache = regexp.MustCompile("^minecraft/local/crash_assistant/[0-9]+_[0-9]+_((app|mod)[.]jar|gpu-detect-jni[.]dll)$")

func packRuntimeState(name string) bool {
	if path.Dir(name) == "minecraft/crash-reports" && path.Ext(name) == ".txt" {
		return true
	}
	if dir := path.Dir(name); (dir == "minecraft/resourcepacks" || dir == "minecraft/shaderpacks") && strings.EqualFold(path.Ext(name), ".zip") {
		return true
	}
	switch name {
	case "minecraft/heracles_options.json", "minecraft/servers.essential.dat", "minecraft/config/crash_assistant/crash_assistant_localization_overrides/README.md", "minecraft/local/crash_assistant/gpu-detect-jni-README.MD", "minecraft/icon.png", "minecraft/servers.dat", "minecraft/servers.dat_old", "minecraft/usercache.json", "minecraft/realms_persistence.json", "minecraft/downloads/log.json":
		return true
	}
	if strings.HasPrefix(name, "minecraft/local/crash_assistant/") {
		return path.Ext(name) == ".tmp" || path.Ext(name) == ".info"
	}
	if strings.HasPrefix(name, "minecraft/.mixin.out/class/") {
		return path.Ext(name) == ".class"
	}
	return false
}

func reusablePack(ctx context.Context, dir *os.Root, plan packPlan) bool {
	return checkPack(ctx, dir, plan, false)
}

// Retire before cleanup. A failure to detach is fatal, but a failure to
// deduplicate must leave the detached files intact and never block play.
func retireFabric(ctx context.Context, root *os.Root, id string, entries []fs.DirEntry) error {
	old := filepath.Join(id, "minecraft", ".fabric")
	st, err := root.Lstat(old)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return invalidPack
	}
	prefix := ".retired-fabric-" + id + "-"
	name := prefix + rand.Text()
	if err := root.Rename(old, name); err != nil {
		return err
	}
	current := fabricDir(root, name)
	if current == nil {
		return nil
	}
	// Compare only with this profile's earlier retirements. Never modify
	// those folders, or inspect legacy folders without a profile ID.
	budget := fabricBudget{files: 16_384, bytes: 1 << 30}
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok || !packIDSuffix.MatchString(suffix) || !entry.IsDir() {
			continue
		}
		if ctx.Err() != nil || budget.files <= 0 || budget.bytes <= 0 {
			break
		}
		if prior := fabricDir(root, entry.Name()); prior != nil {
			budget.pruneCopies(ctx, current, prior, ".")
			prior.Close()
		}
	}
	current.Close()
	if after, err := root.Lstat(name); err == nil && os.SameFile(st, after) {
		root.Remove(name) // only succeeds for an empty directory
	}
	return nil
}

// Open one directory component at a time, refusing even internal links.
func fabricDir(parent *os.Root, name string) *os.Root {
	st, err := parent.Lstat(name)
	if err != nil || !st.IsDir() {
		return nil
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil
	}
	if actual, err := dir.Stat("."); err != nil || !os.SameFile(st, actual) {
		dir.Close()
		return nil
	}
	return dir
}

// Bound both directory scans and hashing across all earlier retirements.
type fabricBudget struct {
	files int
	bytes int64
}

func (budget *fabricBudget) pruneCopies(ctx context.Context, current, prior *os.Root, subdir string) {
	if budget.files <= 0 {
		return
	}
	dir, err := current.Open(".")
	if err != nil {
		return
	}
	entries, err := dir.ReadDir(budget.files)
	dir.Close()
	if err != nil {
		return
	}
	budget.files -= len(entries)
	for _, entry := range entries {
		if ctx.Err() != nil || budget.bytes <= 0 {
			return
		}
		name := entry.Name()
		if entry.IsDir() {
			if subdir != "remappedJars" && !(subdir == "." && (name == "processedMods" || name == "remappedJars")) {
				continue
			}
			next := fabricDir(current, name)
			if next == nil {
				continue
			}
			if prev := fabricDir(prior, name); prev != nil {
				budget.pruneCopies(ctx, next, prev, path.Join(subdir, name))
				prev.Close()
			}
			st, err := next.Stat(".")
			next.Close()
			if after, e := current.Lstat(name); e == nil && err == nil && os.SameFile(st, after) {
				current.Remove(name) // empty cache directories only
			}
			continue
		}
		if path.Ext(name) == ".jar" && (subdir == "processedMods" || path.Dir(subdir) == "remappedJars") {
			budget.pruneJar(ctx, current, prior, name)
		}
	}
}

func (budget *fabricBudget) pruneJar(ctx context.Context, current, prior *os.Root, name string) {
	a, e1 := current.Lstat(name)
	b, e2 := prior.Lstat(name)
	if e1 != nil || e2 != nil || !a.Mode().IsRegular() || !b.Mode().IsRegular() || a.Size() != b.Size() || a.Size() > 256<<20 {
		return
	}
	budget.bytes -= a.Size()
	if budget.bytes < 0 {
		return
	}
	digest := func(dir *os.Root, st os.FileInfo) string {
		f, err := dir.Open(name)
		if err != nil {
			return ""
		}
		defer f.Close()
		if actual, err := f.Stat(); err != nil || !os.SameFile(st, actual) {
			return ""
		}
		return cacheDigest(f, st.Size())
	}
	unchanged := func(dir *os.Root, st os.FileInfo) bool {
		after, err := dir.Lstat(name)
		return err == nil && os.SameFile(st, after) && after.Size() == st.Size() && after.ModTime().Equal(st.ModTime())
	}
	if sum := digest(current, a); sum != "" && sum == digest(prior, b) && ctx.Err() == nil && unchanged(prior, b) && unchanged(current, a) {
		current.Remove(name)
	}
}

// Direct play rebuilds Fabric's generated jars outside the reviewed plan.
// Only ignore that directory when the caller detaches it before reuse.
func checkPack(ctx context.Context, dir *os.Root, plan packPlan, direct bool) bool {
	return inspectPack(ctx, dir, plan, direct, nil)
}

// Use the installer's exact reuse policy for the review. When collecting
// differences, keep scanning after ordinary mismatches but never follow a link.
func inspectPack(ctx context.Context, dir *os.Root, plan packPlan, direct bool, report *packCheck) bool {
	matched := 0
	var seen map[string]bool
	if report != nil {
		seen = make(map[string]bool, len(plan))
	}
	cache := map[string]bool{}
	var cached int64
	// A review reports on what a reuse would check after removing the cache.
	quilt := (direct || report != nil) && quiltPlan(plan)
	err := fs.WalkDir(dir.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return invalidPack
		}
		if d.IsDir() {
			if direct && !quilt && name == "minecraft/.fabric" || quilt && slices.Contains(quiltCaches, name) {
				return fs.SkipDir
			}
			if name == "." || name == "minecraft" || strings.HasPrefix(name, "minecraft/") {
				return nil
			}
			return invalidPack
		}
		st, e := d.Info()
		if e != nil || !st.Mode().IsRegular() {
			return invalidPack
		}
		file, ok := plan[name]
		if !ok {
			if packRuntimeState(name) {
				return nil
			}
			if (path.Dir(name) == "minecraft/.fabric/processedMods" && path.Ext(name) == ".jar") || crashCache.MatchString(name) {
				if st.Size() > 256<<20 || len(cache) > 2000 {
					return invalidPack
				}
				cached += st.Size()
				if cached > 512<<20 {
					return invalidPack
				}
				f, e := dir.Open(name)
				if e != nil {
					return e
				}
				digest := cacheDigest(f, st.Size())
				f.Close()
				if digest == "" {
					return invalidPack
				}
				cache[digest] = true
				return nil
			}
			if strings.HasSuffix(strings.ToLower(name), ".jar") || strings.HasSuffix(strings.ToLower(name), ".jar.disabled") {
				return report.difference("Extra", name)
			}
			if strings.HasPrefix(name, "minecraft/logs/") || strings.HasPrefix(name, "minecraft/screenshots/") || strings.HasPrefix(name, "minecraft/saves/") {
				return nil
			}
			if !strings.HasPrefix(name, "minecraft/") || !packSettingsPath(strings.TrimPrefix(name, "minecraft/")) {
				return invalidPack
			}
		} else {
			matched++
			if report != nil {
				seen[name] = true
			}
		}
		if file.remote != nil {
			if !copyPackLocal(ctx, dir, name, file.remote, io.Discard) {
				return report.difference("Changed or unreadable", name)
			}
			return nil
		}
		if st.Size() > 2<<20 {
			return invalidPack
		}
		f, e := dir.Open(name)
		if e != nil {
			return e
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, (2<<20)+1))
		if e != nil || int64(len(b)) != st.Size() {
			return invalidPack
		}
		if strings.HasPrefix(name, "minecraft/") && packSettingsPath(strings.TrimPrefix(name, "minecraft/")) && utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 {
			return nil
		}
		if !samePackMetadata(name, b, file.data) {
			return report.difference("Changed", name)
		}
		return nil
	})
	if report != nil && err == nil {
		for _, name := range slices.Sorted(maps.Keys(plan)) {
			if !seen[name] {
				report.difference("Missing", name)
			}
		}
		if report.Differences > 0 {
			return false
		}
	}
	return err == nil && matched == len(plan) && verifyPackCache(ctx, dir, plan, cache)
}

// A partial download belongs only to this open staging file. On a retry
// rehash the existing bytes together with the response before caching anything.
func fetchPackFile(ctx context.Context, client *http.Client, e *packcheck.Entry, dst *os.File) (bool, error) {
	if len(e.Downloads) != 1 {
		return false, manualMissing
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.Downloads[0], nil)
	if err != nil {
		return false, invalidPack
	}
	reset := func() error {
		if err := dst.Truncate(0); err != nil {
			return err
		}
		_, err := dst.Seek(0, 0)
		return err
	}
	offset, err := dst.Seek(0, io.SeekCurrent)
	if err != nil {
		return false, err
	}
	if offset >= e.Size {
		if err = reset(); err != nil {
			return false, err
		}
		offset = 0
	}
	req.Header.Set("User-Agent", "GameHarbor/0.1 (https://github.com/chasefkss-creator/game-harbor)")
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	res, err := client.Do(req)
	if err != nil {
		return true, err
	}
	defer res.Body.Close()
	code := res.StatusCode
	validSize := func(n int64) bool { return res.ContentLength < 0 || res.ContentLength == n }
	switch {
	case code == http.StatusOK && validSize(e.Size):
		if offset > 0 {
			if err = reset(); err != nil {
				return false, err
			}
		}
		err = verifyPackStream(ctx, e, res.Body, dst)
	case offset > 0 && code == http.StatusPartialContent && validSize(e.Size-offset) &&
		res.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", offset, e.Size-1, e.Size):
		stream := io.MultiReader(io.NewSectionReader(dst, 0, offset), io.TeeReader(res.Body, dst))
		err = verifyPackStream(ctx, e, stream, io.Discard)
	default:
		badRange := offset > 0 && (code == http.StatusPartialContent || code == http.StatusRequestedRangeNotSatisfiable)
		if badRange {
			if err = reset(); err != nil {
				return false, err
			}
		}
		retry := badRange || code == 200 || code == 408 || code == 429 || code >= 500 && code < 600
		return retry, fmt.Errorf("Modrinth did not return the expected file (HTTP %d).", code)
	}
	var disk *os.PathError
	return !errors.As(err, &disk), err
}

// One failed install may retain its completed public downloads. Keep opaque
// payloads out of all Prism instances. Never cache a local profile, override,
// credential, URL, manifest or invitation, or trust the cached filename.
const retryDirectory = "pack-retry-v1"
const retryMarker = ".busy" // obsolete presence-only marker
const retryLock = retryDirectory + ".lock"
const retryTemp = ".payload.part"

type packRetry struct {
	dir    *os.Root
	mu     sync.Mutex
	wanted map[string]int64
	lock   *os.File
	write  bool
}

func retryBlob(e *packcheck.Entry) string {
	digest := strings.ToLower(e.Hashes.SHA512)
	if !packHashFormat.MatchString(digest) {
		return ""
	}
	return digest + ".blob"
}

func removeRetryFile(root *os.Root, name string) bool {
	st, err := root.Lstat(name)
	return os.IsNotExist(err) || (err == nil && st.Mode().IsRegular() && root.Remove(name) == nil)
}

// Failure here only disables caching. A broken or linked cache must not
// prevent fresh downloads or redirect files into a different directory.
func openPackRetry(home, instances string, plan packPlan) *packRetry {
	if !filepath.IsAbs(home) || !filepath.IsAbs(instances) {
		return nil
	}
	base, err := filepath.EvalSymlinks(home)
	if err != nil || base != filepath.Clean(home) {
		return nil
	}
	prism, err := filepath.EvalSymlinks(instances)
	if err != nil {
		return nil
	}
	rel, err := filepath.Rel(prism, filepath.Join(base, retryDirectory))
	if err == nil && filepath.IsLocal(rel) {
		return nil
	}
	parent, err := os.OpenRoot(base)
	if err != nil {
		return nil
	}
	defer parent.Close()
	if err = parent.Mkdir(retryDirectory, 0700); err != nil && !os.IsExist(err) {
		return nil
	}
	st, err := parent.Lstat(retryDirectory)
	if err != nil || !st.IsDir() || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil
	}
	dir, err := parent.OpenRoot(retryDirectory)
	if err != nil {
		return nil
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(st, opened) {
		dir.Close()
		return nil
	}
	// Keep the same empty file across runs. Ownership is the OS lock, which
	// is released on process exit. Never unlink a potentially locked inode.
	if st, e := parent.Lstat(retryLock); e == nil && (!st.Mode().IsRegular() || st.Size() != 0) || e != nil && !os.IsNotExist(e) {
		dir.Close()
		return nil
	}
	lock, err := parent.OpenFile(retryLock, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		dir.Close()
		return nil
	}
	st, err = parent.Lstat(retryLock)
	actual, statErr := lock.Stat()
	if err != nil || statErr != nil || !st.Mode().IsRegular() || st.Size() != 0 || !os.SameFile(st, actual) || !lockRetryFile(lock) {
		lock.Close()
		dir.Close()
		return nil
	}
	cache := &packRetry{dir: dir, wanted: map[string]int64{}, lock: lock}
	ok := false
	defer func() {
		if !ok {
			cache.close(false)
		}
	}()
	// Only current-plan blobs survive, bounded by the same 2 GiB and 1,500
	// file limits as planClientPack. Remove a failed copy before reuse.
	var total int64
	for _, f := range plan {
		if f.remote == nil {
			continue
		}
		name := retryBlob(f.remote)
		if name == "" || f.remote.Size <= 0 || f.remote.Size > 256<<20 {
			return nil
		}
		total += f.remote.Size
		if total > 2<<30 {
			return nil
		}
		cache.wanted[name] = f.remote.Size
	}
	if len(cache.wanted) > 1500 || !removeRetryFile(dir, retryTemp) || !removeRetryFile(dir, retryMarker) {
		return nil
	}
	list, err := dir.Open(".")
	if err != nil {
		return nil
	}
	items, err := list.ReadDir(1502)
	list.Close()
	if err != nil && !errors.Is(err, io.EOF) || len(items) > 1500 {
		return nil
	}
	for _, item := range items {
		name := item.Name()
		key, blob := strings.CutSuffix(name, ".blob")
		if !blob || !packHashFormat.MatchString(key) {
			return nil
		}
		fi, err := dir.Lstat(name)
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		if size, keep := cache.wanted[name]; !keep || fi.Size() != size {
			if !removeRetryFile(dir, name) {
				return nil
			}
		}
	}
	cache.checkSpace(uint64(total), retryFreeBytes(prism), retryFreeBytes(filepath.Join(base, retryDirectory)))
	ok = true
	return cache
}

// Staging comes first. Reserve room for launcher settings and filesystem
// overhead on both volumes. Under pressure, allow reads but skip new copies.
// If the old cache itself crowds out the install, free it before staging.
func (c *packRetry) checkSpace(total, stageFree, cacheFree uint64) {
	const margin = 64 << 20
	c.write = stageFree >= 2*total+margin && cacheFree >= 2*total+margin
	if stageFree < total+margin {
		for name := range c.wanted {
			removeRetryFile(c.dir, name)
		}
	}
}

func (c *packRetry) close(success bool) {
	if c == nil {
		return
	}
	if success {
		for name := range c.wanted {
			removeRetryFile(c.dir, name)
		}
	}
	c.dir.Close()
	c.lock.Close()
}

// A new invitation always supplies the expected size and both hashes again.
// An invalid cache hit is discarded, and the caller truncates its stage file.
func (c *packRetry) reuse(ctx context.Context, e *packcheck.Entry, dst io.Writer) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	name := retryBlob(e)
	if c.wanted[name] != e.Size {
		return false
	}
	if copyPackLocal(ctx, c.dir, name, e, dst) {
		return true
	}
	if ctx.Err() == nil {
		removeRetryFile(c.dir, name)
	}
	return false
}

func (c *packRetry) keep(ctx context.Context, stage *os.Root, name string, e *packcheck.Entry) {
	if c == nil || !c.write || ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := retryBlob(e)
	if c.wanted[key] != e.Size || ctx.Err() != nil {
		return
	}
	if _, err := c.dir.Lstat(key); !os.IsNotExist(err) {
		return
	}
	tmp, err := c.dir.OpenFile(retryTemp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	ok := copyPackLocal(ctx, stage, name, e, tmp)
	if tmp.Close() != nil || !ok || c.dir.Rename(retryTemp, key) != nil {
		removeRetryFile(c.dir, retryTemp)
	}
}

func stagePackFile(ctx context.Context, client *http.Client, stage, root *os.Root, candidates []string, name string, e *packcheck.Entry, retryCache *packRetry) (err error) {
	dst, err := stage.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dst.Close()) }()
	for _, source := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if copyPackLocal(ctx, root, source, e, dst) {
			return nil
		}
		if err = dst.Truncate(0); err != nil {
			return err
		}
		if _, err = dst.Seek(0, 0); err != nil {
			return err
		}
	}
	if retryCache != nil {
		if retryCache.reuse(ctx, e, dst) {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err = dst.Truncate(0); err != nil {
			return err
		}
		if _, err = dst.Seek(0, 0); err != nil {
			return err
		}
	}
	// Resume only this file and verify both hashes from byte zero. Never retry a
	// redirect, a permanent HTTP failure, a disk failure, or a cancelled job.
	for attempt := 0; ; attempt++ {
		retry, downloadErr := fetchPackFile(ctx, client, e, dst)
		if downloadErr == nil {
			retryCache.keep(ctx, stage, name, e)
			return nil
		}
		if !retry || attempt == 2 {
			return downloadErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After((250 * time.Millisecond) << (2 * attempt)):
		}
	}
}

// Prefer the most recently used profile for this release. A damaged instance
// can still be reviewed by its managed name, but never reused on that basis.
func previousProfile(instances, digest string) string {
	if !filepath.IsAbs(instances) || !packHashFormat.MatchString(digest) {
		return ""
	}
	root, err := os.OpenRoot(instances)
	if err != nil {
		return ""
	}
	defer root.Close()
	entries, _ := fs.ReadDir(root.FS(), ".")
	prefix := "GameHarbor-" + digest[:16] + "-"
	var newest time.Time
	var recent, damaged string
	for _, d := range entries {
		name := d.Name()
		if !d.IsDir() || !strings.HasPrefix(name, prefix) || !packIDSuffix.MatchString(name[len(prefix):]) {
			continue
		}
		dir, err := root.OpenRoot(name)
		if err != nil {
			continue
		}
		cfg, err := dir.Lstat("instance.cfg")
		if err == nil && cfg.Mode().IsRegular() && cfg.ModTime().After(newest) && string(prismSmall(dir, "harbor.sha512")) == digest {
			newest = cfg.ModTime()
			recent = name
		} else if recent == "" {
			damaged = name
		}
		dir.Close()
	}
	if recent == "" {
		return damaged
	}
	return recent
}

func installClientPack(ctx context.Context, client *http.Client, instances, game string, info *packcheck.ReviewInfo, progress func(int, int)) (string, error) {
	return installClientPackWithRetry(ctx, client, instances, game, info, progress, "")
}

func installClientPackWithRetry(ctx context.Context, client *http.Client, instances, game string, info *packcheck.ReviewInfo, progress func(int, int), home string) (string, error) {
	return installPackWithRetry(ctx, client, instances, game, info, progress, home, false)
}

func installPackWithRetry(ctx context.Context, client *http.Client, instances, game string, info *packcheck.ReviewInfo, progress func(int, int), home string, direct bool) (string, error) {
	return installPackFrom(ctx, client, instances, game, info, progress, home, direct, nil, nil)
}

// prior lists files in earlier profiles by SHA-512. They are only candidates:
// staging checks the size and both hashes before keeping any copy.
func installPackFrom(ctx context.Context, client *http.Client, instances, game string, info *packcheck.ReviewInfo, progress func(int, int), home string, direct bool, prior map[string][]string, carry *updateExtras) (string, error) {
	id, err := installClientAttempt(ctx, client, instances, game, info, progress, home, direct, prior, carry)
	// Manual files are stored under home, so that second attempt cannot help.
	if home != "" && ctx.Err() == nil && retryDiskFull(err) && len(info.Manual) == 0 {
		// Free-space checks are advisory. The failed attempt has now removed
		// its stage and released cached blobs. Retry just once without caching.
		id, err = installClientAttempt(ctx, client, instances, game, info, progress, "", direct, prior, carry)
	}
	if retryDiskFull(err) {
		return "", fmt.Errorf("Free some disk space and try again. %w", err)
	}
	return id, err
}

func installClientAttempt(ctx context.Context, client *http.Client, instances, game string, info *packcheck.ReviewInfo, progress func(int, int), home string, direct bool, prior map[string][]string, carry *updateExtras) (id string, resultErr error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if client == nil || !filepath.IsAbs(instances) {
		return "", invalidPack
	}
	plan, err := planClientPack(game, info)
	if err != nil {
		return "", err
	}
	var downloads []string
	for name, f := range plan {
		if f.remote != nil {
			downloads = append(downloads, name)
		}
	}
	if progress == nil {
		progress = func(int, int) {}
	}
	if len(downloads) == 0 {
		return "", invalidPack
	}
	progress(0, len(downloads))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err = os.MkdirAll(instances, 0700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(instances)
	if err != nil {
		return "", err
	}
	defer root.Close()
	prefix := "GameHarbor-" + info.Digest[:16] + "-"
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return "", err
	}
	var candidates []string
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) || !packIDSuffix.MatchString(entry.Name()[len(prefix):]) {
			continue
		}
		dir, e := root.OpenRoot(entry.Name())
		if e != nil {
			continue
		}
		quilt := quiltPlan(plan)
		ok := carry == nil && checkPack(ctx, dir, plan, direct || quilt)
		dir.Close()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if ok {
			if quilt {
				existing, e := root.OpenRoot(entry.Name())
				hasCache := false
				if e == nil {
					for _, name := range quiltCaches {
						if _, e := existing.Lstat(name); e == nil {
							hasCache = true
						}
					}
					existing.Close()
				}
				// Keep a possibly running profile untouched. Its verified JARs
				// can populate a fresh profile without carrying executable caches.
				if hasCache {
					candidates = append(candidates, entry.Name())
					continue
				}
			}
			if direct {
				if e := retireFabric(ctx, root, entry.Name(), entries); e != nil {
					return "", e
				}
			}
			progress(len(downloads), len(downloads))
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return entry.Name(), nil
		}
		candidates = append(candidates, entry.Name())
	}
	retryCache := openPackRetry(home, instances, plan)
	published := false
	defer func() { retryCache.close(published || retryDiskFull(resultErr)) }()
	suffix := rand.Text()
	staging := ".harbor-stage-" + suffix
	id = prefix + suffix
	// Write new files only. Older profiles are strictly read-only, even
	// when an unsafe setting causes us to rebuild from verified payloads.
	if err = root.Mkdir(staging, 0700); err != nil {
		return "", err
	}
	defer root.RemoveAll(staging)
	stage, err := root.OpenRoot(staging)
	if err != nil {
		return "", err
	}
	defer stage.Close()
	for name, f := range plan {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if dir := path.Dir(name); dir != "." {
			if err = stage.MkdirAll(dir, 0700); err != nil {
				return "", err
			}
		}
		if f.remote == nil && name != "instance.cfg" {
			if err = stage.WriteFile(name, f.data, 0600); err != nil {
				return "", err
			}
		}
	}
	if carry != nil {
		if err = carry.stage(ctx, root, stage, plan); err != nil {
			return "", err
		}
	}
	pinned := &http.Client{Transport: client.Transport, Timeout: client.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	jobs := make(chan string, len(downloads))
	for _, name := range downloads {
		jobs <- name
	}
	close(jobs)
	for range min(5, len(downloads)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for name := range jobs {
				if ctx.Err() != nil {
					return
				}
				var sources []string
				for _, id := range candidates {
					sources = append(sources, id+"/"+name)
				}
				sources = append(sources, prior[strings.ToLower(plan[name].remote.Hashes.SHA512)]...)
				var e error
				if plan[name].manual {
					e = stageManual(ctx, home, stage, root, sources, name, plan[name].remote)
				} else {
					e = stagePackFile(ctx, pinned, stage, root, sources, name, plan[name].remote, retryCache)
				}
				if e != nil {
					cancel(fmt.Errorf("%s: %w", path.Base(name), e))
					return
				}
				mu.Lock()
				done++
				progress(done, len(downloads))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if err = context.Cause(ctx); err != nil {
		return "", err
	}
	// A fresh profile with no options otherwise stops on Minecraft's first-run
	// narrator introduction before it processes Quick Play. Leave accessibility
	// choices at their defaults and never change an existing profile or pack file.
	if info.Loader == "forge" || info.Loader == "neoforge" {
		if _, ok := plan["minecraft/options.txt"]; !ok {
			if err := stage.WriteFile("minecraft/options.txt", []byte("onboardAccessibility:false\n"), 0600); err != nil {
				return "", err
			}
		}
	}
	// Add Prism's discoverable configuration only once every payload is verified.
	if err = stage.WriteFile("instance.cfg", plan["instance.cfg"].data, 0600); err != nil {
		return "", err
	}
	if err = stage.Close(); err != nil {
		return "", err
	}
	if _, e := root.Lstat(id); !os.IsNotExist(e) {
		return "", fs.ErrExist
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err = root.Rename(staging, id); err != nil {
		return "", err
	}
	published = true
	return id, nil
}
