package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Do not open the configured Java path or pass any settings text to the UI.
var (
	prismJavaVersion = regexp.MustCompile("^(?:1\\.)?([1-9][0-9]?)(?:[._+-][0-9A-Za-z._+-]+)?$")
	prismHeapFlag    = regexp.MustCompile("(?:^|\\s)-X(?:ms|mx)")
	prismMiB         = regexp.MustCompile("^[1-9][0-9]{0,6}$")
)

func prismGeneral(raw []byte) map[string]string {
	settings := map[string]string{}
	for line := range strings.Lines(string(raw)) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && line != "[General]" {
			break
		}
		if key, value, ok := strings.Cut(line, "="); ok {
			settings[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), "\"")
		}
	}
	return settings
}

func prismRuntime(raw []byte) map[string]any {
	var defaults map[string]string
	if root, err := openPrismDir(filepath.Join(os.Getenv("APPDATA"), "PrismLauncher")); err == nil {
		defer root.Close()
		if cfg, _, err := readPrismToken(root, "prismlauncher.cfg", 1<<20); err == nil {
			defaults = prismGeneral(cfg)
		}
	}
	local := prismGeneral(raw)
	selected := func(key string) map[string]string {
		if local[key] == "true" {
			return local
		}
		return defaults
	}
	java, memory := selected("OverrideJavaLocation"), selected("OverrideMemory")
	commands := selected("OverrideCommands")
	major, bits := 0, 0
	if m := prismJavaVersion.FindStringSubmatch(java["JavaVersion"]); m != nil {
		major, _ = strconv.Atoi(m[1])
	}
	arch := java["JavaRealArchitecture"]
	if arch == "" {
		arch = java["JavaArchitecture"]
	}
	switch strings.ToLower(arch) {
	case "64", "x86_64", "amd64", "aarch64", "arm64", "x64":
		bits = 64
	case "32", "x86", "i386", "i686":
		bits = 32
	}
	mib := func(key string) int {
		if !prismMiB.MatchString(memory[key]) {
			return 0
		}
		n, _ := strconv.Atoi(memory[key])
		return n
	}
	return map[string]any{
		"override": local["OverrideJavaLocation"] == "true", "memoryOverride": local["OverrideMemory"] == "true",
		"major": major, "bits": bits, "minimum": mib("MinMemAlloc"), "maximum": mib("MaxMemAlloc"),
		"heapFlags": prismHeapFlag.MatchString(selected("OverrideJavaArgs")["JvmArgs"]),
		"hooks":     commands["PreLoadCommand"] != "" || commands["PreLaunchCommand"] != "" || commands["WrapperCommand"] != "" || commands["PostExitCommand"] != "",
		"automatic": defaults["AutomaticJavaSwitch"] == "true" || java["AutomaticJava"] == "true",
		"pinned":    defaults["PinnedJavaPaths"] != "" && defaults["PinnedJavaPaths"] != "{}",
	}
}

func prismClient(id, op string) (any, error) {
	_, root, instance, err := openPrismInstance(id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	defer instance.Close()
	raw, _, err := readPrismToken(instance, "instance.cfg", 1<<20)
	if err != nil {
		return nil, err
	}
	if op == "clientruntime" {
		return prismRuntime(raw), nil
	}
	game, _, err := openPrismGame(instance)
	if err != nil {
		return nil, err
	}
	if game != nil {
		defer game.Close()
	}
	logs := []map[string]any{}
	skipped := false
	for _, source := range []string{"log", "launcher"} {
		_, a, err := prismEvidence(instance, game, source, false, prismCursor{}, 0, time.Now().UnixMilli())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			skipped = true
			continue
		}
		if a.source != "" {
			logs = append(logs, map[string]any{"source": source, "modified": a.stamp / int64(time.Millisecond), "events": a.events})
		}
	}
	return map[string]any{"logs": logs, "skipped": skipped}, nil
}
