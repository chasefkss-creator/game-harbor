package minecraft

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Reuse this test binary as a stand-in for Prism's Windows runtimes. Both
// report Java 8, but the older one fails before startup with the Forge flag.
func TestMain(m *testing.M) {
	if os.Getenv("GH_JAVA_FIXTURE") == "1" {
		if strings.Contains(os.Args[0], "jre-legacy") {
			if slices.Contains(os.Args, "-XX:ActiveProcessorCount=3") {
				fmt.Fprintln(os.Stderr, "Unrecognized VM option 'ActiveProcessorCount=3'")
				os.Exit(1)
			}
			fmt.Fprintln(os.Stderr, "    java.version = 1.8.0_51")
		} else {
			fmt.Fprintln(os.Stderr, "    java.version = 1.8.0_514")
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestCrazyCraftJavaSelection(t *testing.T) {
	root := t.TempDir()
	for _, key := range []string{"PATH", "APPDATA", "ProgramFiles", "JAVA_HOME"} {
		t.Setenv(key, root)
	}
	t.Setenv("GH_JAVA_FIXTURE", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	install := func(name string) string {
		t.Helper()
		path := filepath.Join(root, "PrismLauncher", "java", name, "bin", "java.exe")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, fixture, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	legacy := install("jre-legacy")
	release, _ := FindRelease("1.16.5")
	var phase string
	report := func(msg string) { phase = msg }
	// An invalid cache root stops managed setup before any download.
	if java, err := serverJava(t.Context(), "", release, report); err == nil || java != "" || !strings.Contains(phase, "Setting up Java 8") {
		t.Fatalf("expected managed Java after incompatible Prism runtime, got %q, %v, %q", java, err, phase)
	}
	phase = ""
	compatible := install("temurin-8")
	if java, err := serverJava(t.Context(), "", release, report); err != nil || java != compatible || phase != "" {
		t.Fatalf("expected next compatible runtime, got %q, %v, %q", java, err, phase)
	}
	other := Release{Version: "1.12.2", Java: 8}
	if java, err := serverJava(t.Context(), "", other, report); err != nil || java != legacy {
		t.Fatalf("unrelated Java 8 selection changed, got %q, %v", java, err)
	}
}
