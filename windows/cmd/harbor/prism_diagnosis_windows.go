package main

import (
	"regexp"
	"slices"
	"sort"
	"strings"
)

// The WebView gets a closed vocabulary. Never put matched text, paths, player
// names or the settings used for comparisons in this result.
type prismFinding struct {
	Code       string `json:"code"`
	Source     string `json:"source"`
	Confidence string `json:"confidence"`
}

type prismDiagnosis struct {
	Watching bool           `json:"watching"`
	Baseline bool           `json:"baseline"`
	State    string         `json:"state"`
	Skipped  bool           `json:"skipped"`
	Previous bool           `json:"previous"`
	Findings []prismFinding `json:"findings"`
	Changes  []string       `json:"changes"`
}

var (
	prismPrefix    = regexp.MustCompile(`^(?:\d\d:\d\d:\d\d(?:\.\d+)?\s*)?(?:\[[^\]]{1,128}\]\s*:?\s*)+`)
	prismNoise     = regexp.MustCompile(`(?:\[|/)(?:chat|warn(?:ing)?|info|debug|trace|system chat)\]`)
	prismExit      = regexp.MustCompile(`^process (?:exited with code|ended with exit code) (-?\d+)\.?$`)
	prismCrashed   = regexp.MustCompile(`^process crashed(?: with exitcode -?\d+)?\.?$`)
	prismException = regexp.MustCompile(`^(?:[\w$]+\.)*([\w$]+(?:exception|error))(?::\s*(.*))?$`)
	prismThread    = regexp.MustCompile(`^exception in thread "[^"]+"\s+`)
)

// Match the diagnostic at the start of a message or its exception detail.
// Keep these categories and weights aligned with portable/runtime/prism_diagnostics.py.
var prismDiagnosticRules = []struct {
	code    string
	pattern *regexp.Regexp
}{
	{"archive", regexp.MustCompile(`(?i)^(?:ZipException: (?:zip END header not found|invalid (?:LOC|CEN|END) header|zip file is empty|invalid entry CRC)|Invalid or corrupt jarfile\b)`)},
	{"lock", regexp.MustCompile(`(?i)^(?:(?:OverlappingFileLockException|SessionLockException|AlreadyLockedException)\b|Failed to lock world\b|The process cannot access the file because it is being used by another process\b)`)},
	{"config", regexp.MustCompile(`(?i)^(?:ConfigLoadingException\b|Failed (?:to load|loading) config file\b|MalformedJsonException\b)`)},
	{"arguments", regexp.MustCompile(`(?i)^(?:Unrecognized VM option\b|Improperly specified VM option\b|Invalid initial heap size\b|Initial heap size set to a larger value than the maximum heap size\b)`)},
	{"registry", regexp.MustCompile(`(?i)^(?:Failed to load registries due to above errors\b|Errors in currently selected datapacks prevented the world from loading\b)`)},
	{"java", regexp.MustCompile(`(?i)^(?:UnsupportedClassVersionError\b|Unsupported class file major version\b|Mod .+ requires .*of 'Java' \(java\))`)},
	{"reserve", regexp.MustCompile(`(?i)^(?:Could not reserve enough space\b|Invalid maximum heap size\b)`)},
	{"threads", regexp.MustCompile(`(?i)^(?:(?:OutOfMemoryError: )?unable to create native thread\b|OutOfMemoryError: unable to create new native thread\b)`)},
	{"vram", regexp.MustCompile(`(?i)^(?:(?:OutOfMemoryError: )?(?:out of (?:video|device) memory|VK_ERROR_OUT_OF_DEVICE_MEMORY|GL_OUT_OF_MEMORY|out of graphics memory)\b)`)},
	{"heap", regexp.MustCompile(`(?i)^(?:OutOfMemoryError: (?:Java heap space|GC overhead limit exceeded|Requested array size exceeds VM limit)\b)`)},
	{"memory", regexp.MustCompile(`(?i)^(?:OutOfMemoryError\b|Native memory allocation\b|There is insufficient memory for the Java Runtime\b)`)},
	{"disk", regexp.MustCompile(`(?i)^(?:No space left on device\b|There is not enough space on the disk\b|Disk quota exceeded\b)`)},
	{"access", regexp.MustCompile(`(?i)^(?:AccessDeniedException\b|Permission denied\b|Access is denied\b)`)},
	{"duplicate", regexp.MustCompile(`(?i)^(?:DuplicateMods?(?:Found)?Exception\b|Duplicate mods? (?:found|id)\b|Duplicate versions for mod\b)`)},
	{"dependencies", regexp.MustCompile(`(?i)^(?:Missing (?:or unsupported )?mandatory dependencies\b|MissingModsException\b|(?:Incompatible mods found! )?Mod .+ requires .+(?:which is missing|is not installed))`)},
	{"conflict", regexp.MustCompile(`(?i)^(?:Incompatible mods found!|ModResolutionException\b|MixinApplyError\b|Mixin apply failed\b|MixinTransformerError\b|InvalidMixinException\b|InjectionError\b|NoSuchMethodError\b|NoClassDefFoundError\b|ModLoadingException\b)`)},
	{"vintagefix", regexp.MustCompile(`(?i)^at org\.embeddedt\.vintagefix\.stitcher\.TurboStitcher\.getSlots\(`)},
	{"graphics", regexp.MustCompile(`(?i)^(?:GLFW error 6554[23]\b|VK_ERROR_DEVICE_LOST\b|Failed to (?:create window|initialize OpenGL)\b)`)},
	{"native", regexp.MustCompile(`(?i)^(?:EXCEPTION_ACCESS_VIOLATION\b|SIG(?:SEGV|BUS|ILL|ABRT)\b|A fatal error has been detected by the Java Runtime Environment)`)},
	{"launch", regexp.MustCompile(`(?i)^(?:Could not find or load main class\b|Could not create the Java Virtual Machine\b)`)},
}

func prismCause(line string) string {
	line = strings.TrimPrefix(line, prismThread.FindString(line))
	detail := ""
	if match := prismException.FindStringSubmatch(line); match != nil {
		line, detail = match[1], match[2]
		line += ": " + detail
	}
	for _, rule := range prismDiagnosticRules {
		if rule.pattern.MatchString(line) || detail != "" && rule.pattern.MatchString(detail) {
			return rule.code
		}
	}
	return ""
}

type prismAttempt struct {
	source   string
	stamp    int64
	exit     string
	previous bool
	causes   []string
	events   []string
}

func parsePrismAttempt(source string, stamp int64, raw []byte) prismAttempt {
	a := prismAttempt{source: source, stamp: stamp}
	for rawLine := range strings.Lines(strings.ToLower(string(raw))) {
		line := strings.TrimSpace(rawLine)
		if len(line) > 4096 || strings.Contains(line, "[chat]") {
			continue
		}
		prefix := prismPrefix.FindString(line)
		if prismNoise.MatchString(prefix) {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, prefix))
		exit := ""
		if m := prismExit.FindStringSubmatch(line); m != nil {
			switch m[1] {
			case "0":
				exit = "success"
			case "130", "137", "143", "-9", "-15", "-1073741510":
				exit = "interrupted"
			default:
				exit = "failed"
			}
		} else if prismCrashed.MatchString(line) {
			exit = "failed"
		} else if msg := strings.TrimSuffix(line, "."); msg == "process was killed" || msg == "process was killed by user" {
			exit = "interrupted"
		}
		line = strings.TrimPrefix(strings.TrimPrefix(strings.TrimLeft(line, "# "), "error: "), "- ")
		cause := strings.HasPrefix(line, "caused by:")
		code := prismCause(strings.TrimSpace(strings.TrimPrefix(line, "caused by:")))
		if exit == "" && code == "" {
			continue
		}
		event := code
		if exit != "" {
			event = exit
		}
		if len(a.events) == 24 {
			a.events = slices.Delete(a.events, 0, 1)
		}
		a.events = append(a.events, event)
		if a.exit != "" {
			a.previous = a.previous || a.exit != "success"
			a.causes = nil
			a.exit = ""
		}
		if code != "" {
			// A repeated exception must not gain weight by repetition.
			i := slices.Index(a.causes, code)
			if cause {
				if i >= 0 {
					a.causes = slices.Delete(a.causes, i, i+1)
				}
				a.causes = slices.Insert(a.causes, 0, code)
			} else if i < 0 {
				a.causes = append(a.causes, code)
			}
		}
		a.exit = exit
	}
	return a
}

func (d *prismDiagnosis) rank(attempts []prismAttempt, repeated ...string) {
	if len(attempts) == 0 {
		return
	}
	d.State = "unknown"
	var exit string
	var exited, report, failure int64
	for _, a := range attempts {
		d.Previous = d.Previous || a.previous
		if a.exit != "" && a.stamp >= exited {
			exit, exited = a.exit, a.stamp
		}
		if len(a.causes) > 0 {
			failure = max(failure, a.stamp)
		}
		if a.source == "report" || a.source == "jvm" {
			report = max(report, a.stamp)
		}
	}
	if exit == "success" {
		if max(report, failure) <= exited {
			d.State = "success"
			d.Previous = d.Previous || report != 0
		}
		return
	}
	// A specific crash report or JVM failure carries more weight than a
	// general launcher message. A nested cause outranks its wrapper.
	type candidate struct {
		finding prismFinding
		score   int
	}
	var ranked []candidate
	for _, a := range attempts {
		priority := map[string]int{"report": 4, "jvm": 4, "log": 2, "launcher": 1}[a.source]
		for i, code := range a.causes {
			confidence := "high"
			score := priority
			if i == 0 {
				score++
			}
			if code == "conflict" || code == "launch" || code == "memory" {
				confidence = "medium"
				score -= 4
			}
			if slices.Contains(repeated, code) {
				confidence = "medium"
				score -= 2
			}
			ranked = append(ranked, candidate{prismFinding{code, a.source, confidence}, score})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	if exit == "interrupted" && (len(ranked) == 0 || ranked[0].finding.Confidence != "high") {
		d.State = "interrupted"
		return
	}
	seen := map[string]bool{}
	for _, c := range ranked {
		if seen[c.finding.Code] {
			continue
		}
		if c.score == ranked[0].score && c.finding.Source != ranked[0].finding.Source {
			d.Findings = []prismFinding{}
			return
		}
		seen[c.finding.Code] = true
		d.Findings = append(d.Findings, c.finding)
		if len(d.Findings) == 3 {
			break
		}
	}
	if len(d.Findings) > 0 {
		d.State = "found"
	}
}
