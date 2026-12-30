package launcher

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	launcherLibBaseURL     = "https://libraries.minecraft.net/"
	launcherLibMaxMetadata = 16 << 20
	launcherLibMaxFileSize = 512 << 20
	launcherLibMaxSegment  = 200
)

// LibraryFile is one file a Minecraft version needs from Mojang's library
// server. It is only a plan: nothing has been downloaded or checked on disk.
type LibraryFile struct {
	// Name is the Maven coordinate, including any classifier.
	Name string
	// Path is a validated, slash-separated path relative to the libraries folder.
	Path string
	URL  string
	// SHA1 is 40 lowercase hexadecimal characters.
	SHA1 string
	Size int64
	// Native reports that the jar carries binaries for the planned platform.
	Native bool
	// Extract reports that the jar must be unpacked into the natives folder and
	// left off the classpath. Newer versions ship natives with Extract false:
	// those jars stay on the classpath and LWJGL unpacks them itself.
	Extract bool
	// ExtractExclude lists archive entry prefixes to skip when extracting.
	ExtractExclude []string
}

type launcherLibMetadata struct {
	InheritsFrom string             `json:"inheritsFrom"`
	Libraries    []launcherLibEntry `json:"libraries"`
}

type launcherLibEntry struct {
	Name      string `json:"name"`
	Downloads struct {
		Artifact    *launcherLibDownload            `json:"artifact"`
		Classifiers map[string]*launcherLibDownload `json:"classifiers"`
	} `json:"downloads"`
	Natives map[string]string `json:"natives"`
	Rules   json.RawMessage   `json:"rules"`
	Extract json.RawMessage   `json:"extract"`
}

type launcherLibDownload struct {
	Path string `json:"path"`
	URL  string `json:"url"`
	SHA1 string `json:"sha1"`
	Size int64  `json:"size"`
}

type launcherLibRule struct {
	Action string          `json:"action"`
	OS     json.RawMessage `json:"os"`
}

type launcherLibRuleOS struct {
	Name    *string `json:"name"`
	Arch    *string `json:"arch"`
	Version *string `json:"version"`
}

type launcherLibCoordinate struct {
	group, artifact, version, classifier string
}

// PlanLibraries selects the library files that a vanilla version's metadata
// requires on goos and goarch, in metadata order. goarch must describe the Java
// runtime that will load the libraries, which can differ from this process.
//
// Anything it cannot evaluate with certainty, such as an OS version condition
// that applies to goos, is an error rather than a guess.
func PlanLibraries(metadata []byte, goos, goarch string) ([]LibraryFile, error) {
	if goos != "windows" && goos != "linux" {
		return nil, fmt.Errorf("unsupported operating system %q", goos)
	}
	if goarch != "amd64" && goarch != "386" && goarch != "arm64" {
		return nil, fmt.Errorf("unsupported architecture %q", goarch)
	}
	if len(metadata) > launcherLibMaxMetadata {
		return nil, errors.New("version metadata is too large")
	}
	var version launcherLibMetadata
	if err := json.Unmarshal(metadata, &version); err != nil {
		return nil, fmt.Errorf("read version metadata: %w", err)
	}
	if version.InheritsFrom != "" {
		return nil, fmt.Errorf("version metadata inherits from %q and must be merged first", version.InheritsFrom)
	}
	if len(version.Libraries) == 0 {
		return nil, errors.New("version metadata lists no libraries")
	}

	plan := launcherLibPlan{seen: map[string]int{}}
	// Modules offering natives for goos, and whether one suited goarch.
	nativeFound := map[string]bool{}
	var nativeOrder []string
	for i, entry := range version.Libraries {
		fail := func(err error) ([]LibraryFile, error) {
			return nil, fmt.Errorf("library %d (%q): %w", i, entry.Name, err)
		}
		coord, err := launcherLibParseName(entry.Name)
		if err != nil {
			return fail(err)
		}
		allowed, err := launcherLibAllowed(entry.Rules, goos, goarch)
		if err != nil {
			return fail(err)
		}
		if !allowed {
			continue
		}

		if len(entry.Natives) > 0 {
			if coord.classifier != "" {
				return fail(errors.New("has both a classifier and a natives table"))
			}
			if err := launcherLibAddLegacy(&plan, entry, coord, goos, goarch); err != nil {
				return fail(err)
			}
			continue
		}

		nativeOS, nativeArch, err := launcherLibClassifierTarget(coord.classifier, goos)
		if err != nil {
			return fail(err)
		}
		if nativeOS != "" {
			if nativeOS != goos {
				continue
			}
			module := coord.group + ":" + coord.artifact
			if _, known := nativeFound[module]; !known {
				nativeOrder = append(nativeOrder, module)
				nativeFound[module] = false
			}
			if nativeArch != goarch {
				continue
			}
			nativeFound[module] = true
		}
		file, err := launcherLibFile(coord, entry.Downloads.Artifact)
		if err != nil {
			return fail(err)
		}
		file.Native = nativeOS != ""
		if err := plan.add(file); err != nil {
			return fail(err)
		}
	}
	for _, module := range nativeOrder {
		if !nativeFound[module] && !launcherLibOptionalNative(module) {
			return nil, fmt.Errorf("library %s has no native files for %s/%s", module, goos, goarch)
		}
	}
	if len(plan.files) == 0 {
		return nil, fmt.Errorf("version metadata has no libraries for %s/%s", goos, goarch)
	}
	return plan.files, nil
}

// launcherLibAddLegacy handles entries up to 1.18, where one entry can hold a
// classpath jar and per-platform jars whose contents are extracted.
func launcherLibAddLegacy(plan *launcherLibPlan, entry launcherLibEntry, coord launcherLibCoordinate, goos, goarch string) error {
	if entry.Downloads.Artifact != nil {
		file, err := launcherLibFile(coord, entry.Downloads.Artifact)
		if err != nil {
			return err
		}
		if err := plan.add(file); err != nil {
			return err
		}
	}
	classifier, ok := entry.Natives[goos]
	if !ok {
		return nil
	}
	bits := "64"
	switch goarch {
	case "386":
		bits = "32"
	case "arm64":
		return errors.New("has no native files for arm64")
	}
	classifier = strings.ReplaceAll(classifier, "${arch}", bits)
	if err := launcherLibCheckSegment(classifier); err != nil {
		return fmt.Errorf("native classifier: %w", err)
	}
	exclude, err := launcherLibExclusions(entry.Extract)
	if err != nil {
		return err
	}
	coord.classifier = classifier
	file, err := launcherLibFile(coord, entry.Downloads.Classifiers[classifier])
	if err != nil {
		return err
	}
	file.Native, file.Extract, file.ExtractExclude = true, true, exclude
	return plan.add(file)
}

type launcherLibPlan struct {
	files []LibraryFile
	seen  map[string]int
}

// add appends file, dropping exact repeats (1.13 to 1.18 list many jars twice).
// Paths compare without case because Windows would store them as one file.
func (p *launcherLibPlan) add(file LibraryFile) error {
	key := strings.ToLower(file.Path)
	if i, ok := p.seen[key]; ok {
		old := p.files[i]
		if old.Path != file.Path || old.SHA1 != file.SHA1 || old.Size != file.Size ||
			old.Extract != file.Extract || !slices.Equal(old.ExtractExclude, file.ExtractExclude) {
			return fmt.Errorf("conflicting entries for %s", file.Path)
		}
		return nil
	}
	p.seen[key] = len(p.files)
	p.files = append(p.files, file)
	return nil
}

func launcherLibFile(coord launcherLibCoordinate, download *launcherLibDownload) (LibraryFile, error) {
	name := coord.group + ":" + coord.artifact + ":" + coord.version
	base := coord.artifact + "-" + coord.version
	if coord.classifier != "" {
		name += ":" + coord.classifier
		base += "-" + coord.classifier
	}
	if download == nil {
		return LibraryFile{}, fmt.Errorf("no download listed for %s", name)
	}
	path := strings.ReplaceAll(coord.group, ".", "/") + "/" + coord.artifact + "/" + coord.version + "/" + base + ".jar"
	for _, segment := range strings.Split(path, "/") {
		if err := launcherLibCheckSegment(segment); err != nil {
			return LibraryFile{}, err
		}
	}
	if download.Path != path {
		return LibraryFile{}, fmt.Errorf("path %q does not match %s", download.Path, name)
	}
	if download.URL != launcherLibBaseURL+path {
		return LibraryFile{}, fmt.Errorf("untrusted download address %q", download.URL)
	}
	if digest, err := hex.DecodeString(download.SHA1); err != nil || len(digest) != 20 {
		return LibraryFile{}, fmt.Errorf("invalid SHA-1 %q", download.SHA1)
	}
	if download.Size <= 0 || download.Size > launcherLibMaxFileSize {
		return LibraryFile{}, fmt.Errorf("invalid size %d", download.Size)
	}
	return LibraryFile{
		Name: name,
		Path: path,
		URL:  download.URL,
		SHA1: strings.ToLower(download.SHA1),
		Size: download.Size,
	}, nil
}

func launcherLibParseName(name string) (launcherLibCoordinate, error) {
	parts := strings.Split(strings.TrimSuffix(name, "@jar"), ":")
	if len(parts) != 3 && len(parts) != 4 {
		return launcherLibCoordinate{}, errors.New("invalid Maven name")
	}
	for _, part := range append(strings.Split(parts[0], "."), parts[1:]...) {
		if err := launcherLibCheckSegment(part); err != nil {
			return launcherLibCoordinate{}, fmt.Errorf("invalid Maven name: %w", err)
		}
	}
	coord := launcherLibCoordinate{group: parts[0], artifact: parts[1], version: parts[2]}
	if len(parts) == 4 {
		coord.classifier = parts[3]
	}
	return coord, nil
}

// launcherLibCheckSegment accepts only names that are one ordinary path element
// on both Windows and Linux.
func launcherLibCheckSegment(segment string) error {
	if segment == "" || len(segment) > launcherLibMaxSegment {
		return errors.New("empty or overlong path element")
	}
	for i := 0; i < len(segment); i++ {
		c := segment[i]
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
		if !alnum && (i == 0 || c != '.' && c != '-' && c != '+') {
			return fmt.Errorf("unsafe path element %q", segment)
		}
	}
	if strings.HasSuffix(segment, ".") || strings.Contains(segment, "..") {
		return fmt.Errorf("unsafe path element %q", segment)
	}
	device, _, _ := strings.Cut(strings.ToLower(segment), ".")
	reserved := device == "con" || device == "prn" || device == "aux" || device == "nul"
	if len(device) == 4 && (strings.HasPrefix(device, "com") || strings.HasPrefix(device, "lpt")) {
		reserved = device[3] >= '0' && device[3] <= '9'
	}
	if reserved {
		return fmt.Errorf("path element %q is reserved on Windows", segment)
	}
	return nil
}

// launcherLibAllowed applies Mojang's rules: no rules means allowed, otherwise
// the last rule that applies decides and the default is disallowed.
func launcherLibAllowed(raw json.RawMessage, goos, goarch string) (bool, error) {
	if raw == nil {
		return true, nil
	}
	var rules []launcherLibRule
	if err := launcherLibStrict(raw, &rules); err != nil {
		return false, fmt.Errorf("unsupported rules: %w", err)
	}
	if len(rules) == 0 {
		return true, nil
	}
	allowed := false
	for _, rule := range rules {
		if rule.Action != "allow" && rule.Action != "disallow" {
			return false, fmt.Errorf("unsupported rule action %q", rule.Action)
		}
		applies, err := launcherLibRuleApplies(rule.OS, goos, goarch)
		if err != nil {
			return false, err
		}
		if applies {
			allowed = rule.Action == "allow"
		}
	}
	return allowed, nil
}

func launcherLibRuleApplies(raw json.RawMessage, goos, goarch string) (bool, error) {
	if raw == nil {
		return true, nil
	}
	var condition launcherLibRuleOS
	if err := launcherLibStrict(raw, &condition); err != nil {
		return false, fmt.Errorf("unsupported OS rule: %w", err)
	}
	if condition.Name == nil && condition.Arch == nil && condition.Version == nil {
		return false, errors.New("empty OS rule")
	}
	applies := true
	if condition.Name != nil {
		switch *condition.Name {
		case "windows", "linux", "osx":
			applies = *condition.Name == goos
		default:
			return false, fmt.Errorf("unsupported OS rule name %q", *condition.Name)
		}
	}
	if condition.Arch != nil {
		arch := launcherLibArch(*condition.Arch)
		if arch == "" {
			return false, fmt.Errorf("unsupported OS rule architecture %q", *condition.Arch)
		}
		applies = applies && arch == goarch
	}
	// The running OS version is not an input, so a version condition only has a
	// certain answer when the rest of the rule already excludes this platform.
	if applies && condition.Version != nil {
		return false, fmt.Errorf("cannot evaluate OS version rule %q", *condition.Version)
	}
	return applies, nil
}

func launcherLibArch(name string) string {
	switch name {
	case "x86", "32":
		return "386"
	case "x86_64", "amd64", "x64", "64":
		return "amd64"
	case "arm64", "aarch64", "aarch_64":
		return "arm64"
	case "arm32", "ppc64le", "riscv64":
		return name
	}
	return ""
}

// launcherLibClassifierTarget reads the platform from classifiers such as
// natives-windows-arm64 and linux-x86_64. Mojang's rules for those entries name
// only the OS, so the architecture has to come from here. It returns an empty
// OS for classifiers that are not platform specific.
func launcherLibClassifierTarget(classifier, goos string) (targetOS, targetArch string, err error) {
	rest, natives := strings.CutPrefix(classifier, "natives-")
	name, arch, hasArch := strings.Cut(rest, "-")
	switch name {
	case "windows", "linux":
		targetOS = name
	case "osx", "macos":
		return "osx", "", nil
	default:
		if natives {
			return "", "", fmt.Errorf("unsupported native classifier %q", classifier)
		}
		return "", "", nil
	}
	if targetOS != goos {
		return targetOS, "", nil
	}
	if natives && !hasArch {
		return targetOS, "amd64", nil
	}
	if targetArch = launcherLibArch(arch); targetArch == "" {
		return "", "", fmt.Errorf("unsupported native classifier %q", classifier)
	}
	return targetOS, targetArch, nil
}

// launcherLibOptionalNative lists modules the game runs without: the narrator,
// the Tracy profiler, and Netty's faster transports.
func launcherLibOptionalNative(module string) bool {
	return module == "com.mojang:text2speech" || module == "com.mojang:jtracy" ||
		strings.HasPrefix(module, "io.netty:")
}

func launcherLibExclusions(raw json.RawMessage) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	var extract struct {
		Exclude []string `json:"exclude"`
	}
	if err := launcherLibStrict(raw, &extract); err != nil {
		return nil, fmt.Errorf("unsupported extract settings: %w", err)
	}
	for _, prefix := range extract.Exclude {
		for _, element := range strings.Split(strings.TrimSuffix(prefix, "/"), "/") {
			if err := launcherLibCheckSegment(element); err != nil {
				return nil, fmt.Errorf("extract exclusion %q: %w", prefix, err)
			}
		}
	}
	return extract.Exclude, nil
}

// launcherLibStrict rejects null and fields it does not know, so a condition
// added to the format later cannot be silently ignored.
func launcherLibStrict(raw json.RawMessage, target any) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New("unexpected null")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}
