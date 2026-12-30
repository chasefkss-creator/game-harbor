package launcher

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const launcherLibTestSHA1 = "0123456789abcdef0123456789abcdef01234567"

// launcherLibTestDownload returns a valid download object for a Maven name.
func launcherLibTestDownload(name string) string {
	parts := strings.Split(name, ":")
	path := strings.ReplaceAll(parts[0], ".", "/") + "/" + parts[1] + "/" + parts[2] + "/" + strings.Join(parts[1:], "-") + ".jar"
	return fmt.Sprintf(`{"path":%q,"url":%q,"sha1":%q,"size":1234}`, path, "https://libraries.minecraft.net/"+path, launcherLibTestSHA1)
}

// launcherLibTestEntry returns a library with one artifact; extra is appended
// to the object, for example `,"rules":[...]`.
func launcherLibTestEntry(name, extra string) string {
	return fmt.Sprintf(`{"name":%q,"downloads":{"artifact":%s}%s}`, name, launcherLibTestDownload(name), extra)
}

func launcherLibTestLegacy(name, natives, extra string, classifiers ...string) string {
	var downloads []string
	for _, classifier := range classifiers {
		downloads = append(downloads, fmt.Sprintf("%q:%s", classifier, launcherLibTestDownload(name+":"+classifier)))
	}
	return fmt.Sprintf(`{"name":%q,"downloads":{"classifiers":{%s}},"natives":%s%s}`, name, strings.Join(downloads, ","), natives, extra)
}

func launcherLibTestMetadata(entries ...string) []byte {
	return []byte(`{"id":"test","libraries":[` + strings.Join(entries, ",") + `]}`)
}

func launcherLibTestNames(files []LibraryFile) []string {
	var names []string
	for _, file := range files {
		names = append(names, file.Name)
	}
	return names
}

func launcherLibTestOS(name string) string {
	return fmt.Sprintf(`,"rules":[{"action":"allow","os":{"name":%q}}]`, name)
}

func TestPlanLibrariesLegacy1122(t *testing.T) {
	notMac := `,"rules":[{"action":"allow"},{"action":"disallow","os":{"name":"osx"}}]`
	allNatives := `{"linux":"natives-linux","osx":"natives-osx","windows":"natives-windows"}`
	metadata := launcherLibTestMetadata(
		launcherLibTestEntry("com.mojang:patchy:1.3.9", ""),
		launcherLibTestEntry("org.lwjgl.lwjgl:lwjgl:2.9.4-nightly-20150209", notMac),
		launcherLibTestLegacy("org.lwjgl.lwjgl:lwjgl-platform:2.9.4-nightly-20150209", allNatives,
			`,"extract":{"exclude":["META-INF/"]}`+notMac, "natives-linux", "natives-osx", "natives-windows"),
		launcherLibTestEntry("org.lwjgl.lwjgl:lwjgl:2.9.2-nightly-20140822", launcherLibTestOS("osx")),
		launcherLibTestEntry("ca.weblite:java-objc-bridge:1.0.0", launcherLibTestOS("osx")),
	)
	for _, goos := range []string{"windows", "linux"} {
		files, err := PlanLibraries(metadata, goos, "amd64")
		if err != nil {
			t.Fatalf("%s: %v", goos, err)
		}
		want := []string{
			"com.mojang:patchy:1.3.9",
			"org.lwjgl.lwjgl:lwjgl:2.9.4-nightly-20150209",
			"org.lwjgl.lwjgl:lwjgl-platform:2.9.4-nightly-20150209:natives-" + goos,
		}
		if got := launcherLibTestNames(files); !slices.Equal(got, want) {
			t.Fatalf("%s: got %q, want %q", goos, got, want)
		}
		if files[0].Native || files[0].Extract || files[0].ExtractExclude != nil {
			t.Errorf("%s: plain jar marked native: %+v", goos, files[0])
		}
		native := files[2]
		path := "org/lwjgl/lwjgl/lwjgl-platform/2.9.4-nightly-20150209/lwjgl-platform-2.9.4-nightly-20150209-natives-" + goos + ".jar"
		if native.Path != path || native.URL != "https://libraries.minecraft.net/"+path ||
			native.SHA1 != launcherLibTestSHA1 || native.Size != 1234 {
			t.Errorf("%s: unexpected native file: %+v", goos, native)
		}
		if !native.Native || !native.Extract || !slices.Equal(native.ExtractExclude, []string{"META-INF/"}) {
			t.Errorf("%s: unexpected extraction plan: %+v", goos, native)
		}
	}
	if files, err := PlanLibraries(metadata, "windows", "arm64"); err == nil || files != nil {
		t.Errorf("arm64 with x86-only natives: got %v, %v", files, err)
	}
}

func TestPlanLibrariesLegacyArchPlaceholder(t *testing.T) {
	metadata := launcherLibTestMetadata(launcherLibTestLegacy("tv.twitch:twitch-platform:5.16",
		`{"windows":"natives-windows-${arch}"}`, "", "natives-windows-32", "natives-windows-64"))
	for goarch, bits := range map[string]string{"amd64": "64", "386": "32"} {
		files, err := PlanLibraries(metadata, "windows", goarch)
		if err != nil {
			t.Fatalf("%s: %v", goarch, err)
		}
		if len(files) != 1 || !strings.HasSuffix(files[0].Path, "-natives-windows-"+bits+".jar") {
			t.Errorf("%s: got %+v", goarch, files)
		}
	}
}

func TestPlanLibrariesMergesRepeatedArtifacts(t *testing.T) {
	name := "org.lwjgl:lwjgl:3.2.2"
	combined := fmt.Sprintf(`{"name":%q,"downloads":{"artifact":%s,"classifiers":{"natives-linux":%s}},"natives":{"linux":"natives-linux"}}`,
		name, launcherLibTestDownload(name), launcherLibTestDownload(name+":natives-linux"))
	files, err := PlanLibraries(launcherLibTestMetadata(launcherLibTestEntry(name, ""), combined), "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := launcherLibTestNames(files), []string{name, name + ":natives-linux"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	changed := strings.Replace(launcherLibTestEntry(name, ""), "1234", "4321", 1)
	if _, err := PlanLibraries(launcherLibTestMetadata(launcherLibTestEntry(name, ""), changed), "linux", "amd64"); err == nil {
		t.Error("conflicting repeat was accepted")
	}
	recased := launcherLibTestEntry("org.lwjgl:LWJGL:3.2.2", "")
	if _, err := PlanLibraries(launcherLibTestMetadata(launcherLibTestEntry(name, ""), recased), "windows", "amd64"); err == nil {
		t.Error("paths differing only by case were accepted")
	}
}

func TestPlanLibrariesModernNatives(t *testing.T) {
	const lwjgl = "org.lwjgl:lwjgl:3.3.3"
	metadata := launcherLibTestMetadata(
		launcherLibTestEntry(lwjgl, ""),
		launcherLibTestEntry(lwjgl+":natives-linux", launcherLibTestOS("linux")),
		launcherLibTestEntry(lwjgl+":natives-macos", launcherLibTestOS("osx")),
		launcherLibTestEntry(lwjgl+":natives-macos-arm64", launcherLibTestOS("osx")),
		launcherLibTestEntry(lwjgl+":natives-windows", launcherLibTestOS("windows")),
		launcherLibTestEntry(lwjgl+":natives-windows-arm64", launcherLibTestOS("windows")),
		launcherLibTestEntry(lwjgl+":natives-windows-x86", launcherLibTestOS("windows")),
		launcherLibTestEntry("io.netty:netty-transport-native-epoll:4.1.97.Final:linux-aarch_64", launcherLibTestOS("linux")),
		launcherLibTestEntry("io.netty:netty-transport-native-epoll:4.1.97.Final:linux-x86_64", launcherLibTestOS("linux")),
		launcherLibTestEntry("com.mojang:jtracy:1.0.29:natives-windows", launcherLibTestOS("windows")),
	)
	tests := []struct {
		goos, goarch string
		want         []string
	}{
		{"windows", "amd64", []string{lwjgl, lwjgl + ":natives-windows", "com.mojang:jtracy:1.0.29:natives-windows"}},
		{"windows", "386", []string{lwjgl, lwjgl + ":natives-windows-x86"}},
		{"windows", "arm64", []string{lwjgl, lwjgl + ":natives-windows-arm64"}},
		{"linux", "amd64", []string{lwjgl, lwjgl + ":natives-linux", "io.netty:netty-transport-native-epoll:4.1.97.Final:linux-x86_64"}},
	}
	for _, test := range tests {
		files, err := PlanLibraries(metadata, test.goos, test.goarch)
		if err != nil {
			t.Errorf("%s/%s: %v", test.goos, test.goarch, err)
			continue
		}
		if got := launcherLibTestNames(files); !slices.Equal(got, test.want) {
			t.Errorf("%s/%s: got %q, want %q", test.goos, test.goarch, got, test.want)
			continue
		}
		if files[0].Native || !files[1].Native || files[1].Extract {
			t.Errorf("%s/%s: unexpected native flags: %+v", test.goos, test.goarch, files)
		}
	}
	if files, err := PlanLibraries(metadata, "linux", "arm64"); err == nil || files != nil {
		t.Errorf("missing LWJGL natives: got %v, %v", files, err)
	}
	unknown := launcherLibTestEntry(lwjgl+":natives-windows-mystery", launcherLibTestOS("windows"))
	if _, err := PlanLibraries(launcherLibTestMetadata(unknown), "windows", "amd64"); err == nil {
		t.Error("unknown native architecture was accepted")
	}
}

func TestPlanLibrariesRules(t *testing.T) {
	const base, target = "com.example:base:1", "com.example:target:1"
	tests := []struct {
		name, rules string
		selected    bool
		fails       bool
	}{
		{name: "empty", rules: `[]`, selected: true},
		{name: "allow all", rules: `[{"action":"allow"}]`, selected: true},
		{name: "disallow only", rules: `[{"action":"disallow","os":{"name":"osx"}}]`},
		{name: "last match wins", rules: `[{"action":"allow"},{"action":"disallow","os":{"name":"windows"}}]`},
		{name: "matching arch", rules: `[{"action":"allow","os":{"name":"windows","arch":"x86_64"}}]`, selected: true},
		{name: "other arch", rules: `[{"action":"allow","os":{"arch":"x86"}}]`},
		{name: "version on another OS", rules: `[{"action":"allow"},{"action":"disallow","os":{"name":"osx","version":"^10\\.5\\.\\d$"}}]`, selected: true},
		{name: "version on this OS", rules: `[{"action":"allow","os":{"name":"windows","version":"^10\\."}}]`, fails: true},
		{name: "disallowed version on this OS", rules: `[{"action":"allow"},{"action":"disallow","os":{"name":"windows","version":"^6\\."}}]`, fails: true},
		{name: "version without OS", rules: `[{"action":"allow","os":{"version":"^10\\."}}]`, fails: true},
		{name: "unknown OS", rules: `[{"action":"allow","os":{"name":"beos"}}]`, fails: true},
		{name: "unknown arch", rules: `[{"action":"allow","os":{"arch":"mystery"}}]`, fails: true},
		{name: "unknown action", rules: `[{"action":"maybe"}]`, fails: true},
		{name: "features", rules: `[{"action":"allow","features":{"is_demo_user":true}}]`, fails: true},
		{name: "unknown OS field", rules: `[{"action":"allow","os":{"name":"windows","build":1}}]`, fails: true},
		{name: "empty OS", rules: `[{"action":"allow","os":{}}]`, fails: true},
		{name: "null OS", rules: `[{"action":"allow","os":null}]`, fails: true},
		{name: "null rules", rules: `null`, fails: true},
		{name: "wrong type", rules: `{"action":"allow"}`, fails: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			metadata := launcherLibTestMetadata(launcherLibTestEntry(base, ""), launcherLibTestEntry(target, `,"rules":`+test.rules))
			files, err := PlanLibraries(metadata, "windows", "amd64")
			if test.fails {
				if err == nil || files != nil {
					t.Fatalf("got %v, %v; want an error", files, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(launcherLibTestNames(files), target); got != test.selected {
				t.Errorf("selected = %v, want %v", got, test.selected)
			}
		})
	}
}

func TestPlanLibrariesRejectsBadDownloads(t *testing.T) {
	const name = "com.example:lib:1"
	const address = "https://libraries.minecraft.net/com/example"
	valid := launcherLibTestEntry(name, "")
	tests := []struct{ name, old, new string }{
		{"plain HTTP", "https://", "http://"},
		{"other host", "libraries.minecraft.net", "example.com"},
		{"host suffix", "libraries.minecraft.net", "libraries.minecraft.net.example.com"},
		{"user info", "https://", "https://user@"},
		{"port", "libraries.minecraft.net", "libraries.minecraft.net:8443"},
		{"query", `.jar","sha1"`, `.jar?x=1","sha1"`},
		{"address for another file", address, "https://libraries.minecraft.net/com/other"},
		{"path traversal", `"path":"com/`, `"path":"../com/`},
		{"missing path", `"path":"com/example/lib/1/lib-1.jar",`, ""},
		{"short SHA-1", launcherLibTestSHA1, "0123"},
		{"non-hex SHA-1", launcherLibTestSHA1, strings.Repeat("z", 40)},
		{"zero size", "1234}", "0}"},
		{"negative size", "1234}", "-1}"},
		{"huge size", "1234}", "99999999999}"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			changed := strings.Replace(valid, test.old, test.new, 1)
			if changed == valid {
				t.Fatal("test did not change the entry")
			}
			if files, err := PlanLibraries(launcherLibTestMetadata(changed), "linux", "amd64"); err == nil || files != nil {
				t.Errorf("got %v, %v; want an error", files, err)
			}
		})
	}

	upper := strings.Replace(valid, launcherLibTestSHA1, strings.ToUpper(launcherLibTestSHA1), 1)
	files, err := PlanLibraries(launcherLibTestMetadata(upper), "linux", "amd64")
	if err != nil || len(files) != 1 || files[0].SHA1 != launcherLibTestSHA1 {
		t.Errorf("uppercase SHA-1: got %+v, %v", files, err)
	}
}

func TestPlanLibrariesRejectsBadNames(t *testing.T) {
	for _, name := range []string{
		"", "com.example:lib", "com.example:lib:1:a:b", "com..example:lib:1", "com.example:..:1",
		"com.example:lib:../1", "com.example:lib:1.", `com.example:a\b:1`, "com/example:lib:1",
		"com.example:nul:1", "com.aux.example:lib:1", "com.example:com1:1", "com.example:lib:1:c d",
		"com.example:lib:1@zip", "com.example::1", "com.example:-lib:1",
	} {
		entry := fmt.Sprintf(`{"name":%q,"downloads":{}}`, name)
		if _, err := PlanLibraries(launcherLibTestMetadata(entry), "windows", "amd64"); err == nil {
			t.Errorf("accepted name %q", name)
		} else if !strings.Contains(err.Error(), "invalid Maven name") {
			t.Errorf("name %q failed for another reason: %v", name, err)
		}
	}
}

func TestPlanLibrariesRejectsBadNatives(t *testing.T) {
	const name = "com.example:lib:1"
	natives := `{"linux":"natives-linux"}`
	for label, entry := range map[string]string{
		"missing classifier":  launcherLibTestLegacy(name, natives, ""),
		"unknown placeholder": launcherLibTestLegacy(name, `{"linux":"natives-${mystery}"}`, "", "natives-linux"),
		"exclusion traversal": launcherLibTestLegacy(name, natives, `,"extract":{"exclude":["../"]}`, "natives-linux"),
		"empty exclusion":     launcherLibTestLegacy(name, natives, `,"extract":{"exclude":[""]}`, "natives-linux"),
		"unknown extract key": launcherLibTestLegacy(name, natives, `,"extract":{"include":["a"]}`, "natives-linux"),
		"two native styles":   launcherLibTestLegacy(name+":natives-linux", natives, "", "natives-linux"),
	} {
		if files, err := PlanLibraries(launcherLibTestMetadata(entry), "linux", "amd64"); err == nil || files != nil {
			t.Errorf("%s: got %v, %v; want an error", label, files, err)
		}
	}
}

func TestPlanLibrariesRejectsBadInput(t *testing.T) {
	valid := string(launcherLibTestMetadata(launcherLibTestEntry("com.example:lib:1", "")))
	tests := []struct{ name, metadata, goos, goarch string }{
		{"macOS", valid, "darwin", "arm64"},
		{"architecture", valid, "linux", "riscv64"},
		{"malformed", `{"libraries":[`, "linux", "amd64"},
		{"trailing data", valid + `{}`, "linux", "amd64"},
		{"no libraries", `{"id":"test"}`, "linux", "amd64"},
		{"unmerged parent", strings.Replace(valid, `{"id"`, `{"inheritsFrom":"1.12.2","id"`, 1), "linux", "amd64"},
		{"no download", `{"libraries":[{"name":"com.example:lib:1"}]}`, "linux", "amd64"},
		{"nothing selected", string(launcherLibTestMetadata(launcherLibTestEntry("com.example:lib:1", launcherLibTestOS("osx")))), "linux", "amd64"},
	}
	for _, test := range tests {
		if files, err := PlanLibraries([]byte(test.metadata), test.goos, test.goarch); err == nil || files != nil {
			t.Errorf("%s: got %v, %v; want an error", test.name, files, err)
		}
	}
}
