package launcher

import (
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	launchTestToken = "secret.account-token_1"
	launchTestUUID  = "01234567-89ab-cdef-0123-456789ABCDEF"

	launchTestGame = `"--username","${auth_player_name}","--version","${version_name}","--gameDir","${game_directory}",` +
		`"--assetsDir","${assets_root}","--assetIndex","${assets_index_name}","--uuid","${auth_uuid}","--accessToken","${auth_access_token}",`
	launchTestOptions = `{"rules":[{"action":"allow","features":{"is_demo_user":true}}],"value":"--demo"},` +
		`{"rules":[{"action":"allow","features":{"has_custom_resolution":true}}],"value":["--width","${resolution_width}","--height","${resolution_height}"]}`
	launchTestQuickPlay = `,{"rules":[{"action":"allow","features":{"has_quick_plays_support":true}}],"value":["--quickPlayPath","${quickPlayPath}"]},` +
		`{"rules":[{"action":"allow","features":{"is_quick_play_singleplayer":true}}],"value":["--quickPlaySingleplayer","${quickPlaySingleplayer}"]},` +
		`{"rules":[{"action":"allow","features":{"is_quick_play_multiplayer":true}}],"value":["--quickPlayMultiplayer","${quickPlayMultiplayer}"]},` +
		`{"rules":[{"action":"allow","features":{"is_quick_play_realms":true}}],"value":["--quickPlayRealms","${quickPlayRealms}"]}`
	launchTestPlatform = `{"rules":[{"action":"allow","os":{"name":"osx"}}],"value":["-XstartOnFirstThread"]},` +
		`{"rules":[{"action":"allow","os":{"name":"windows"}}],"value":"-XX:HeapDumpPath=MojangTricksIntelDriversForPerformance_javaw.exe_minecraft.exe.heapdump"},` +
		`{"rules":[{"action":"allow","os":{"name":"windows","version":"^10\\."}}],"value":["-Dos.name=Windows 10","-Dos.version=10.0"]},` +
		`{"rules":[{"action":"allow","os":{"arch":"x86"}}],"value":"-Xss1M"},"-Djava.library.path=${natives_directory}",`
	launchTestJVM = `"-Dminecraft.launcher.brand=${launcher_name}","-Dminecraft.launcher.version=${launcher_version}","-cp","${classpath}"`

	launchTest1710 = `"minecraftArguments":"--username ${auth_player_name} --version ${version_name} --gameDir ${game_directory} --assetsDir ${assets_root} --assetIndex ${assets_index_name} --uuid ${auth_uuid} --accessToken ${auth_access_token} --userProperties ${user_properties} --userType ${user_type}"`
	launchTest1122 = `"minecraftArguments":"--username ${auth_player_name} --version ${version_name} --gameDir ${game_directory} --assetsDir ${assets_root} --assetIndex ${assets_index_name} --uuid ${auth_uuid} --accessToken ${auth_access_token} --userType ${user_type} --versionType ${version_type}"`
	launchTest1165 = `"arguments":{"game":[` + launchTestGame + `"--userType","${user_type}","--versionType","${version_type}",` + launchTestOptions + `],"jvm":[` + launchTestPlatform + launchTestJVM + `]}`
	launchTest1214 = `"arguments":{"game":[` + launchTestGame + `"--clientId","${clientid}","--xuid","${auth_xuid}","--userType","${user_type}","--versionType","${version_type}",` +
		launchTestOptions + launchTestQuickPlay + `],"jvm":[` + launchTestPlatform +
		`"-Djna.tmpdir=${natives_directory}","-Dorg.lwjgl.system.SharedLibraryExtractPath=${natives_directory}","-Dio.netty.native.workdir=${natives_directory}",` + launchTestJVM + `]}`
	// Copied from Mojang's 26.4.1 metadata, except for a shorter default-user-jvm.
	launchTest2641 = `"arguments":{"default-user-jvm":[{"rules":[{"action":"allow","os":{"name":"windows","versionRange":{"max":"10.0.17134"}}}],"value":["-XX:+UseG1GC"]}],` +
		`"game":[` + launchTestGame + `"--clientId","${clientid}","--xuid","${auth_xuid}","--versionType","${version_type}",` + launchTestOptions + launchTestQuickPlay + `],` +
		`"jvm":[{"rules":[{"action":"allow","os":{"name":"osx"}}],"value":["-XstartOnFirstThread"]},` +
		`{"rules":[{"action":"allow","os":{"name":"windows"}}],"value":"-XX:HeapDumpPath=MojangTricksIntelDriversForPerformance_javaw.exe_minecraft.exe.heapdump"},` +
		`{"rules":[{"action":"allow","os":{"arch":"x86"}}],"value":["-Xss1M","-XX:+UnlockDiagnosticVMOptions","-XX:-UseBASE64Intrinsics"]},` +
		`"-XX:StackShadowPages=32","--enable-native-access=ALL-UNNAMED","--add-exports","java.base/jdk.internal.misc=ALL-UNNAMED",` +
		`"-Djava.library.path=${natives_directory}/java","-Djna.tmpdir=${natives_directory}/jna",` +
		`"-Dorg.lwjgl.system.SharedLibraryExtractPath=${natives_directory}/lwjgl","-Dio.netty.native.workdir=${natives_directory}/netty",` + launchTestJVM + `]}`
)

// launchTestPlan is a complete set of planArgumentsFor inputs.
type launchTestPlan struct {
	goos, goarch              string
	client                    PreparedClient
	cp                        Classpath
	java, gameDir, assets     string
	identity                  launchIdentity
	server, cache, loggingXML string
}

// newLaunchTest prepares a small client. edit may change the metadata text.
func newLaunchTest(t *testing.T, goos, version, log4j, arguments string, edit func(string) string) launchTestPlan {
	t.Helper()
	c := &nativesTestCache{t: t, dir: t.TempDir()}
	c.library("org.apache.logging.log4j:log4j-core:"+log4j, []byte("log4j"))
	c.library("test:library:1", []byte("library"))
	jar, _ := c.store("test:client:1", []byte("client"))
	config := []byte("<Configuration/>")
	configSum := fmt.Sprintf("%x", sha1.Sum(config))
	configPath := filepath.Join(c.dir, configSum+".xml")
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	javaMajor := 8
	if strings.HasPrefix(version, "26.") {
		javaMajor = 25
	}
	text := fmt.Sprintf(`{"id":%q,"type":"release","mainClass":"net.minecraft.client.main.Main","assets":"19","assetIndex":{"id":"19"},`+
		`"javaVersion":{"majorVersion":%d},"downloads":{"client":{"sha1":%q,"size":6}},"libraries":[%s],`+
		`"logging":{"client":{"argument":"-Dlog4j.configurationFile=${path}","type":"log4j2-xml","file":{"id":"client-1.12.xml","sha1":%q,"size":%d,"url":"https://piston-data.mojang.com/v1/objects/%s/client-1.12.xml"}}},%s}`,
		version, javaMajor, jar, strings.Join(c.entries, ","), configSum, len(config), configSum, arguments)
	if edit != nil {
		changed := edit(text)
		if changed == text {
			t.Fatal("metadata edit changed nothing")
		}
		text = changed
	}
	client := PreparedClient{
		metadata: []byte(text), VersionID: version, JavaMajor: javaMajor,
		MetadataPath: filepath.Join(c.dir, fmt.Sprintf("%x.json", sha1.Sum([]byte(text)))),
		ClientPath:   filepath.Join(c.dir, jar+".jar"),
	}
	cp := Classpath{
		Entries: []string{
			filepath.Join(c.dir, fmt.Sprintf("%x.jar", sha1.Sum([]byte("log4j")))),
			filepath.Join(c.dir, fmt.Sprintf("%x.jar", sha1.Sum([]byte("library")))),
			client.ClientPath,
		},
		NativesDir: filepath.Join(c.dir, "natives-"+strings.Repeat("A", 26)),
	}
	exe := "java"
	if goos == "windows" {
		exe = "java.exe"
	}
	home := t.TempDir()
	return launchTestPlan{
		goos: goos, goarch: "amd64", client: client, cp: cp, cache: c.dir, loggingXML: configPath,
		java:    filepath.Join(c.dir, "java-"+launcherLibTestSHA1, "bin", exe),
		gameDir: filepath.Join(home, "my game"), assets: filepath.Join(home, "assets"),
		identity: launchIdentity{name: "Player_1", uuid: launchTestUUID, accessToken: launchTestToken},
	}
}

func (p launchTestPlan) plan() (launchCommand, error) {
	return planArgumentsFor(p.goos, p.goarch, p.client, p.cp, p.java, p.gameDir, p.assets, p.identity, p.server)
}

// refuse expects an error that reveals neither the account nor local paths.
func (p launchTestPlan) refuse(t *testing.T) error {
	t.Helper()
	got, err := p.plan()
	if err == nil {
		t.Fatal("accepted")
	}
	if got.program != "" || got.args != nil || got.dir != "" {
		t.Error("returned a command with an error")
	}
	for _, private := range []string{launchTestToken, "Player_1", p.cache, p.gameDir, "evil"} {
		if strings.Contains(err.Error(), private) {
			t.Errorf("error reveals %q", private)
		}
	}
	return err
}

func TestPlanArguments(t *testing.T) {
	heap := "-XX:HeapDumpPath=MojangTricksIntelDriversForPerformance_javaw.exe_minecraft.exe.heapdump"
	tests := []struct {
		version, log4j, arguments string
		modern, quickPlay, config bool
	}{
		{"1.7.10", "2.0-beta9", launchTest1710, false, false, true},
		{"1.12.2", "2.8.1", launchTest1122, false, false, true},
		{"1.16.5", "2.8.1", launchTest1165, true, false, true},
		{"1.21.4", "2.24.1", launchTest1214, true, true, false},
		{"26.4.1", "2.26.0", launchTest2641, false, true, false},
	}
	for _, test := range tests {
		for _, goos := range []string{"linux", "windows"} {
			for _, server := range []string{"", "play.example.org", "192.168.1.20:25570"} {
				t.Run(test.version+" "+goos+" "+server, func(t *testing.T) {
					p := newLaunchTest(t, goos, test.version, test.log4j, test.arguments, nil)
					p.server = server
					got, err := p.plan()
					if err != nil {
						t.Fatal(err)
					}

					want := []string{"-Xms512M", "-Xmx2G"}
					if goos == "windows" {
						want = append(want, heap)
						if test.modern {
							want = append(want, "-Dos.name=Windows 10", "-Dos.version=10.0")
						}
					}
					natives := func(folder string) string { return p.cp.NativesDir }
					if test.version == "26.4.1" {
						want = append(want, "-XX:StackShadowPages=32", "--enable-native-access=ALL-UNNAMED", "--add-exports", "java.base/jdk.internal.misc=ALL-UNNAMED")
						natives = func(folder string) string { return filepath.Join(p.cp.NativesDir, folder) }
					}
					want = append(want, "-Djava.library.path="+natives("java"))
					if test.quickPlay {
						want = append(want, "-Djna.tmpdir="+natives("jna"), "-Dorg.lwjgl.system.SharedLibraryExtractPath="+natives("lwjgl"), "-Dio.netty.native.workdir="+natives("netty"))
					}
					want = append(want, "-Dminecraft.launcher.brand=game-harbor", "-Dminecraft.launcher.version=1",
						"-cp", strings.Join(p.cp.Entries, string(os.PathListSeparator)))
					if test.config {
						want = append(want, "-Dlog4j.configurationFile="+p.loggingXML)
					}
					want = append(want, "net.minecraft.client.main.Main", "--username", "Player_1", "--version", test.version,
						"--gameDir", p.gameDir, "--assetsDir", p.assets, "--assetIndex", "19",
						"--uuid", "0123456789abcdef0123456789abcdef", "--accessToken", launchTestToken)
					switch test.version {
					case "1.7.10":
						want = append(want, "--userProperties", "{}", "--userType", "msa")
					case "26.4.1":
						want = append(want, "--versionType", "release")
					default:
						want = append(want, "--userType", "msa", "--versionType", "release")
					}
					switch {
					case server == "":
					case test.quickPlay:
						want = append(want, "--quickPlayMultiplayer", server)
					case server == "play.example.org":
						want = append(want, "--server", server, "--port", "25565")
					default:
						want = append(want, "--server", "192.168.1.20", "--port", "25570")
					}
					if got.program != p.java || got.dir != p.gameDir {
						t.Errorf("got program %q in %q", got.program, got.dir)
					}
					if !slices.Equal(got.args, want) {
						t.Errorf("got  %q\nwant %q", got.args, want)
					}
				})
			}
		}
	}
}

func TestPlanArgumentsRejectsMetadata(t *testing.T) {
	replace := func(old, new string) func(string) string {
		return func(text string) string { return strings.Replace(text, old, new, 1) }
	}
	for name, edit := range map[string]func(string) string{
		"inherited":            replace(`{"id"`, `{"inheritsFrom":"1.21.4","id"`),
		"empty inheritance":    replace(`{"id"`, `{"inheritsFrom":"","id"`),
		"main class":           replace("net.minecraft.client.main.Main", "evil.Main"),
		"snapshot":             replace(`"type":"release"`, `"type":"snapshot"`),
		"asset index":          replace(`"assetIndex":{"id":"19"}`, `"assetIndex":{"id":"../evil"}`),
		"both forms":           replace(`"arguments":`, `"minecraftArguments":"","arguments":`),
		"neither form":         replace(`"arguments":`, `"other":`),
		"unknown section":      replace(`"jvm":[`, `"evil":[],"jvm":[`),
		"agent":                replace(`"jvm":[`, `"jvm":["-javaagent:evil.jar",`),
		"argument file":        replace(`"jvm":[`, `"jvm":["@evil",`),
		"memory":               replace(`"jvm":[`, `"jvm":["-Xmx64G",`),
		"second classpath":     replace(`"jvm":[`, `"jvm":["-cp","evil.jar",`),
		"repeated classpath":   replace(`"-cp","${classpath}"`, `"-cp","${classpath}","-cp","${classpath}"`),
		"missing classpath":    replace(`,"-cp","${classpath}"`, ``),
		"bare classpath":       replace(`"-cp","${classpath}"`, `"${classpath}"`),
		"unknown game flag":    replace(`"game":[`, `"game":["--evil","1",`),
		"unknown placeholder":  replace(`${auth_uuid}`, `${evil}`),
		"swapped placeholder":  replace(`"--username","${auth_player_name}"`, `"--username","${auth_access_token}"`),
		"mixed placeholder":    replace(`"${version_name}"`, `"evil${version_name}"`),
		"missing account":      replace(`"--accessToken","${auth_access_token}",`, ``),
		"null argument":        replace(`"game":[`, `"game":[null,`),
		"unknown feature":      replace(`"is_demo_user"`, `"evil"`),
		"null feature":         replace(`"is_demo_user":true`, `"is_demo_user":null`),
		"empty features":       replace(`{"is_demo_user":true}`, `{}`),
		"unknown rule field":   replace(`"features":{"is_demo_user":true}`, `"evil":true`),
		"unknown action":       replace(`"action":"allow","features"`, `"action":"evil","features"`),
		"unknown OS":           replace(`{"name":"osx"}`, `{"name":"evil"}`),
		"unknown OS condition": replace(`{"name":"osx"}`, `{"name":"osx","evil":1}`),
		"no rules":             replace(`[{"action":"allow","features":{"is_demo_user":true}}]`, `[]`),
		"unknown entry field":  replace(`"value":"--demo"`, `"value":"--demo","evil":1`),
	} {
		t.Run(name, func(t *testing.T) {
			newLaunchTest(t, "linux", "1.21.4", "2.24.1", launchTest1214, edit).refuse(t)
		})
	}
	export := `"--add-exports","java.base/jdk.internal.misc=ALL-UNNAMED"`
	for name, edit := range map[string]func(string) string{
		"other export":     replace(`java.base/jdk.internal.misc=ALL-UNNAMED`, `java.base/evil=ALL-UNNAMED`),
		"wider export":     replace(`jdk.internal.misc=ALL-UNNAMED`, `jdk.internal.misc=ALL-UNNAMED,evil`),
		"second export":    replace(export, export+`,`+export),
		"bare export flag": replace(export, `"--add-exports"`),
		"bare export":      replace(export, `"java.base/jdk.internal.misc=ALL-UNNAMED"`),
		"crossed operands": replace(export, `"--add-exports","${classpath}"`),
		"open module":      replace("--add-exports", "--add-opens"),
		"stack pages":      replace("StackShadowPages=32", "StackShadowPages=1"),
		"32-bit flag":      replace(`"-XX:StackShadowPages=32"`, `"-XX:+UnlockDiagnosticVMOptions"`),
		"natives folder":   replace("${natives_directory}/jna", "${natives_directory}/evil"),
		"natives parent":   replace("${natives_directory}/java", "${natives_directory}/../java"),
		"mixed natives":    replace("${natives_directory}/jna", "${natives_directory}"),
		"mixed path":       replace("${natives_directory}/java", "${natives_directory}"),
		"two paths":        replace(`"-Djna.tmpdir=`, `"-Djava.library.path=${natives_directory}","-Djna.tmpdir=`),
	} {
		t.Run("26.4.1 "+name, func(t *testing.T) {
			newLaunchTest(t, "linux", "26.4.1", "2.26.0", launchTest2641, edit).refuse(t)
		})
	}
	t.Run("new flags on old Java", func(t *testing.T) {
		newLaunchTest(t, "linux", "1.21.4", "2.24.1", launchTest2641, nil).refuse(t)
		for _, flag := range []string{`"-XX:StackShadowPages=32",`, export + `,`} {
			newLaunchTest(t, "linux", "1.21.4", "2.24.1", launchTest1214, replace(`"jvm":[`, `"jvm":[`+flag)).refuse(t)
		}
	})
	t.Run("unpacked natives in split folders", func(t *testing.T) {
		templates := []string{"-Djava.library.path=${natives_directory}/java", "-cp", "${classpath}"}
		if _, err := launchJVMArguments(templates, Classpath{}, nil, 25); err != nil {
			t.Fatal(err)
		}
		if _, err := launchJVMArguments(templates, Classpath{}, []LibraryFile{{Extract: true}}, 25); err == nil {
			t.Error("accepted")
		}
	})
	t.Run("Windows version", func(t *testing.T) {
		edit := replace(`"version":"^10\\."`, `"version":"^11\\."`)
		newLaunchTest(t, "windows", "1.21.4", "2.24.1", launchTest1214, edit).refuse(t)
	})
	t.Run("legacy flag", func(t *testing.T) {
		newLaunchTest(t, "linux", "1.12.2", "2.8.1", launchTest1122, replace("--userType ${user_type}", "--evil ${user_type}")).refuse(t)
	})
	t.Run("changed after download", func(t *testing.T) {
		p := newLaunchTest(t, "linux", "1.21.4", "2.24.1", launchTest1214, nil)
		p.client.metadata = append(slices.Clone(p.client.metadata), ' ')
		p.refuse(t)
	})
}

func TestPlanArgumentsLogging(t *testing.T) {
	for name, edit := range map[string]func(string) string{
		"argument": func(s string) string {
			return strings.Replace(s, "-Dlog4j.configurationFile=${path}", "-Devil=${path}", 1)
		},
		"host": func(s string) string {
			return strings.Replace(s, "https://piston-data.mojang.com/v1", "https://evil.example/v1", 1)
		},
		"type":    func(s string) string { return strings.Replace(s, "log4j2-xml", "evil", 1) },
		"id":      func(s string) string { return strings.ReplaceAll(s, "client-1.12.xml", "../evil.xml") },
		"missing": func(s string) string { return strings.Replace(s, `"logging":`, `"other":`, 1) },
	} {
		t.Run(name, func(t *testing.T) {
			if err := newLaunchTest(t, "linux", "1.12.2", "2.8.1", launchTest1122, edit).refuse(t); !errors.Is(err, errLaunchLogging) {
				t.Errorf("got %v", err)
			}
		})
	}
	for _, version := range []string{"2.0-beta9", "2.8.1", "2.16.0", "2.17.0-evil", "3.0.0"} {
		p := newLaunchTest(t, "linux", "1.12.2", version, launchTest1122, nil)
		if err := os.WriteFile(p.loggingXML, []byte("<Configuration!>"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := p.refuse(t); !errors.Is(err, errLaunchLogging) {
			t.Errorf("changed file, Log4j %s: got %v", version, err)
		}
		if err := os.Remove(p.loggingXML); err != nil {
			t.Fatal(err)
		}
		if err := p.refuse(t); !errors.Is(err, errLaunchLogging) {
			t.Errorf("missing file, Log4j %s: got %v", version, err)
		}
	}
}

func TestPlanArgumentsRejectsInputs(t *testing.T) {
	for name, edit := range map[string]func(*launchTestPlan){
		"platform":          func(p *launchTestPlan) { p.goos = "darwin" },
		"architecture":      func(p *launchTestPlan) { p.goarch = "arm64" },
		"empty name":        func(p *launchTestPlan) { p.identity.name = "" },
		"name option":       func(p *launchTestPlan) { p.identity.name = "--demo" },
		"UUID":              func(p *launchTestPlan) { p.identity.uuid = "0123" },
		"zero UUID":         func(p *launchTestPlan) { p.identity.uuid = strings.Repeat("0", 32) },
		"no token":          func(p *launchTestPlan) { p.identity.accessToken = "" },
		"token option":      func(p *launchTestPlan) { p.identity.accessToken = "-" + launchTestToken },
		"token newline":     func(p *launchTestPlan) { p.identity.accessToken += "\n" },
		"long token":        func(p *launchTestPlan) { p.identity.accessToken = strings.Repeat("a", 8193) },
		"relative game":     func(p *launchTestPlan) { p.gameDir = "evil-game" },
		"unclean game":      func(p *launchTestPlan) { p.gameDir += string(filepath.Separator) },
		"control character": func(p *launchTestPlan) { p.gameDir += "\n" },
		"game in cache":     func(p *launchTestPlan) { p.gameDir = p.cache },
		"shared folder":     func(p *launchTestPlan) { p.assets = p.gameDir },
		"relative assets":   func(p *launchTestPlan) { p.assets = "assets" },
		"system Java":       func(p *launchTestPlan) { p.java = filepath.Join(filepath.Dir(p.cache), "bin", "java") },
		"relative Java":     func(p *launchTestPlan) { p.java = "java" },
		"other executable":  func(p *launchTestPlan) { p.java = filepath.Join(filepath.Dir(p.java), "evil") },
		"extra jar":         func(p *launchTestPlan) { p.cp.Entries = append(p.cp.Entries, filepath.Join(p.cache, "evil.jar")) },
		"missing jar":       func(p *launchTestPlan) { p.cp.Entries = p.cp.Entries[1:] },
		"natives folder":    func(p *launchTestPlan) { p.cp.NativesDir = p.gameDir },
		"version":           func(p *launchTestPlan) { p.client.VersionID = "1.21.5" },
		"Java version":      func(p *launchTestPlan) { p.client.JavaMajor = 21 },
		"other cache": func(p *launchTestPlan) {
			p.client.MetadataPath = filepath.Join(p.gameDir, filepath.Base(p.client.MetadataPath))
		},
		"empty": func(p *launchTestPlan) { p.client = PreparedClient{} },
	} {
		t.Run(name, func(t *testing.T) {
			p := newLaunchTest(t, "linux", "1.21.4", "2.24.1", launchTest1214, nil)
			edit(&p)
			p.refuse(t)
		})
	}
	t.Run("long Windows command", func(t *testing.T) {
		p := newLaunchTest(t, "windows", "1.21.4", "2.24.1", launchTest1214, nil)
		p.gameDir = filepath.Join(p.gameDir, strings.Repeat("a", launchMaxWindowsCommand))
		p.refuse(t)
	})
}

func TestLaunchServer(t *testing.T) {
	for server, want := range map[string]string{
		"":                       " 0",
		"localhost":              "localhost 0",
		"play.example.org:25566": "play.example.org 25566",
		"3dprinter":              "3dprinter 0",
		"10.0.0.4":               "10.0.0.4 0",
		"127.0.0.1:1":            "127.0.0.1 1",
		"fd00::1":                "fd00::1 0",
		"[fd00::1]:65535":        "fd00::1 65535",
		"[::ffff:192.168.0.2]:9": "192.168.0.2 9",
	} {
		host, port, err := launchServer(server)
		if got := fmt.Sprintf("%s %d", host, port); err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", server, got, err, want)
		}
	}
	for _, server := range []string{
		"8.8.8.8", "[2001:4860::1]:25565", "0.0.0.0", "::", "224.0.0.1", "169.254.1.1", "fe80::1%eth0", "134744072", "0x8.0x8", "1.2.3", "010.0.0.1",
		"host:", "host:0", "host:65536", "host:+1", "host:1:2", ":25565", "[localhost]:1", "[fd00::1", "[fd00::1]1",
		"-host", "--demo", "host-", "a..b", "host.", "a b", "a_b", "a/b", "user@host", "host\n", "höst", strings.Repeat("a", 64), strings.Repeat("a.", 127) + "ab",
	} {
		if host, port, err := launchServer(server); err == nil {
			t.Errorf("%q: accepted as %q %d", server, host, port)
		}
	}
}

func TestLaunchDetailsStayPrivate(t *testing.T) {
	p := newLaunchTest(t, "linux", "1.21.4", "2.24.1", launchTest1214, nil)
	command, err := p.plan()
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{p.identity, &p.identity, command, &command, []launchCommand{command}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			if text := fmt.Sprintf(verb, value); !strings.Contains(text, "[private launch") || strings.Contains(text, launchTestToken) {
				t.Errorf("%s of %T is not redacted", verb, value)
			}
		}
		if raw, err := json.Marshal(value); err == nil {
			t.Errorf("marshaled %T to %d bytes", value, len(raw))
		}
	}
}

// TestPlanArgumentsPublishedMetadata checks real version metadata, offline.
// Set HARBOR_LAUNCHER_CACHE to a cache that PrepareRelease has filled.
func TestPlanArgumentsPublishedMetadata(t *testing.T) {
	cache := os.Getenv("HARBOR_LAUNCHER_CACHE")
	if cache == "" {
		t.Skip("HARBOR_LAUNCHER_CACHE is not set")
	}
	names, err := filepath.Glob(filepath.Join(cache, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, name := range names {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var details versionDetails
		if json.Unmarshal(raw, &details) != nil || details.Downloads.Client.SHA1 == "" {
			continue // asset indexes and Java manifests
		}
		checked++
		for _, goos := range []string{"linux", "windows"} {
			t.Run(details.ID+" "+goos, func(t *testing.T) {
				files, err := PlanLibraries(raw, goos, "amd64")
				if err != nil {
					t.Fatal(err)
				}
				jar := details.Downloads.Client
				p := newLaunchTest(t, goos, "1.21.4", "2.24.1", launchTest1214, nil)
				p.client = PreparedClient{metadata: raw, VersionID: details.ID, JavaMajor: details.JavaVersion.Major,
					MetadataPath: name, ClientPath: filepath.Join(cache, jar.SHA1+".jar")}
				p.cp = Classpath{Entries: launchClasspath(cache, files, jar), NativesDir: filepath.Join(cache, filepath.Base(p.cp.NativesDir))}
				p.java = filepath.Join(cache, "java-"+launcherLibTestSHA1, "bin", filepath.Base(p.java))
				p.server = "play.example.org"
				if _, err := p.plan(); errors.Is(err, errLaunchLogging) {
					t.Log("arguments accepted; logging configuration is not in this cache")
				} else if err != nil {
					t.Fatal(err)
				}
			})
		}
	}
	if checked == 0 {
		t.Fatal("no version metadata found")
	}
}
