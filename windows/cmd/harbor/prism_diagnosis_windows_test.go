package main

import (
	"strings"
	"testing"
)

func TestPrismDetectiveReplay(t *testing.T) {
	const java = "Caused by: java.lang.UnsupportedClassVersionError: Main"
	const flag = "VM Arguments: -XX:+HeapDumpOnOutOfMemoryError"
	for _, row := range []struct{ raw, expected string }{
		{flag, "unknown"},
		{flag + "\n" + java, "java"},
		{"java.io.IOException: No space left on device", "disk"},
		{"Missing or unsupported mandatory dependencies:", "dependencies"},
		{"DuplicateModsFoundException: Duplicate mods found", "duplicate"},
		{"java.lang.OutOfMemoryError: unable to create native thread", "threads"},
		{"Caused by: java.util.zip.ZipException: zip END header not found", "archive"},
		{"Invalid or corrupt jarfile private.jar", "archive"},
		{"java.nio.channels.OverlappingFileLockException", "lock"},
		{"Failed to lock world private", "lock"},
		{"Failed loading config file private", "config"},
		{"Unrecognized VM option bad", "arguments"},
		{"Failed to load registries due to above errors", "registry"},
		{"[CHAT] Failed to lock world private", "unknown"},
		{"A description of Invalid or corrupt jarfile", "unknown"},
		{"java.lang.OutOfMemoryError: Java heap space", "heap"},
		{"Process exited with code 137", "interrupted"},
		{"[CHAT] OutOfMemoryError", "unknown"},
		{"Incompatible mods found!", "conflict"},
		{"java.lang.NullPointerException: Initializing game\n    at org.embeddedt.vintagefix.stitcher.TurboStitcher.getSlots(TurboStitcher.java:156)", "vintagefix"},
		{"VK_ERROR_DEVICE_LOST", "graphics"},
		{java + "\nProcess exited with code 1\nProcess exited with code 0", "success"},
		{"Something went wrong", "unknown"},
		{"-XX:+ExitOnOutOfMemoryError", "unknown"},
		{"-XX:+CrashOnOutOfMemoryError", "unknown"},
		{java + "\n[Launcher] Process exited with code 1\n[Launcher] Process exited with code 0", "success"},
		{"Could not reserve enough space for 4194304KB object heap", "reserve"},
		{"Process exited with code 143", "interrupted"},
		{"Could not find or load main class Main", "launch"},
		{"[CHAT] No space left on device\n" + java, "java"},
		{"EXCEPTION_ACCESS_VIOLATION", "native"},
		{"[01:22:33] [Client/INFO]: [CHAT] VK_ERROR_DEVICE_LOST", "unknown"},
		{"[Client/WARN]: java.lang.OutOfMemoryError: Java heap space", "unknown"},
		{"[ERROR] Example: " + java, "unknown"},
		{"[ERROR] \"java.lang.OutOfMemoryError: Java heap space\"", "unknown"},
		{"[ERROR] java.nio.file.AccessDeniedException: file", "access"},
		{"# EXCEPTION_ACCESS_VIOLATION (0xc0000005)", "native"},
		{"VK_ERROR_OUT_OF_DEVICE_MEMORY", "vram"},
		{"[Client/ERROR]: Incompatible mods found!\n" + java, "java"},
		{"Caused by: java.lang.OutOfMemoryError: Metaspace", "memory"},
		{"[Launcher] Process was killed.", "interrupted"},
		{"Process exited with code 0\n[Launcher] Process was killed by user.", "interrupted"},
		{"[Launcher] Process exited with code -1073741510.", "interrupted"},
		{"Process exited with code 0\n[Launcher] Process crashed with exitcode 1.", "unknown"},
		{"Process exited with code 0\n[Launcher] Process crashed.", "unknown"},
		{"Incompatible mods found!\n[Launcher] Process was killed.", "interrupted"},
		{java + "\n[Launcher] Process exited with code 143", "java"},
		{"java.lang.UnsupportedClassVersionError\nProcess exited with code 1\nProcess exited with code 2", "unknown"},
		{"java.lang.UnsupportedClassVersionError\nProcess exited with code 1\nVK_ERROR_DEVICE_LOST\nProcess exited with code 2", "graphics"},
		{strings.Repeat(java+"\n", 2048), "java"},
	} {
		d := prismDiagnosis{}
		d.rank([]prismAttempt{parsePrismAttempt("log", 1, []byte(row.raw))})
		got := d.State
		if len(d.Findings) > 0 {
			got = d.Findings[0].Code
		}
		if got != row.expected || row.expected == "success" && !d.Previous {
			t.Errorf("%.100q expected %s, got %+v", row.raw, row.expected, d)
		}
	}
}

func TestPrismDetectiveRank(t *testing.T) {
	jvm := parsePrismAttempt("jvm", 2, []byte("# EXCEPTION_ACCESS_VIOLATION"))
	report := parsePrismAttempt("report", 2, []byte("Caused by: java.lang.OutOfMemoryError: Java heap space"))
	log := parsePrismAttempt("log", 1, []byte("Incompatible mods found!"))
	success := parsePrismAttempt("launcher", 1, []byte("Process exited with code 0"))
	for _, attempts := range [][]prismAttempt{{jvm, report}, {success, report}} {
		d := prismDiagnosis{}
		d.rank(attempts)
		if d.State != "unknown" || len(d.Findings) > 0 {
			t.Fatalf("conflicting evidence %+v", d)
		}
	}
	d := prismDiagnosis{}
	d.rank([]prismAttempt{log, report})
	if d.State != "found" || len(d.Findings) != 2 || d.Findings[0] != (prismFinding{"heap", "report", "high"}) {
		t.Fatalf("ranked %+v", d)
	}
}
