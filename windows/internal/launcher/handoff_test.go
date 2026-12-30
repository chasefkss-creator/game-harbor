package launcher

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Run the exact runtime, flags and bootstrap against a tiny fixture. Replace
// the entire classpath first so neither Minecraft nor any mod can execute.
func TestJavaHandoffPublishedReleases(t *testing.T) {
	cache := os.Getenv("HARBOR_HANDOFF_CHECK")
	if cache == "" {
		t.Skip("requires prepared releases and a JDK")
	}
	javac, e := exec.LookPath("javac")
	if e != nil {
		t.Fatal(e)
	}
	fixture := filepath.Join(t.TempDir(), "classes with spaces")
	if e = os.Mkdir(fixture, 0700); e != nil {
		t.Fatal(e)
	}
	for _, main := range []string{launchMainClass, fabricMainClass} {
		n := strings.LastIndexByte(main, '.')
		src := filepath.Join(fixture, main[n+1:]+".java")
		if e = os.WriteFile(src, []byte("package "+main[:n]+"; public class "+main[n+1:]+` {
 public static void main(String[] args){
 java.util.List<String> a=java.util.Arrays.asList(args);
 if(!a.contains("fixture-ticket")||a.contains("FROM_STDIN")||!a.contains("Player_1"))throw new AssertionError();
 if(!a.contains("127.0.0.1:25566")&&!(a.contains("127.0.0.1")&&a.contains("25566")))throw new AssertionError();
 System.out.print("received");
 }}`), 0600); e != nil {
			t.Fatal(e)
		}
		if out, e := exec.Command(javac, "--release", "8", "-d", fixture, src).CombinedOutput(); e != nil {
			t.Fatal(e, string(out))
		}
	}
	for _, tc := range []struct{ game, loader string }{{"1.7.10", ""}, {"1.12.2", ""}, {"1.16.5", "0.16.14"}, {"1.21.4", "0.16.14"}, {"26.4.1", "0.20.1"}} {
		t.Run(tc.game, func(t *testing.T) {
			ctx := t.Context()
			c, e := PrepareClient(ctx, cache, tc.game)
			if e != nil {
				t.Fatal(e)
			}
			files, e := PlanLibraries(c.metadata, runtime.GOOS, runtime.GOARCH)
			if e != nil {
				t.Fatal(e)
			}
			if e = provisionLibraries(ctx, cache, files, http.DefaultTransport); e != nil {
				t.Fatal(e)
			}
			if e = provisionLogging(ctx, cache, c, files, http.DefaultTransport); e != nil {
				t.Fatal(e)
			}
			cp, e := PrepareClasspath(ctx, cache, c, runtime.GOOS, runtime.GOARCH)
			if e != nil {
				t.Fatal(e)
			}
			defer os.RemoveAll(cp.NativesDir)
			java, e := provisionRuntime(ctx, cache, c.metadata, runtime.GOOS, runtime.GOARCH, http.DefaultTransport)
			if e != nil {
				t.Fatal(e)
			}
			plan, e := planArguments(c, cp, java, t.TempDir(), filepath.Join(cache, "assets"), launchIdentity{"Player_1", strings.Repeat("a", 32), "FROM_STDIN"}, "127.0.0.1:25566")
			if e != nil {
				t.Fatal(e)
			}
			if tc.loader != "" {
				plan, e = addFabric(ctx, cache, c, tc.loader, plan, http.DefaultTransport)
				if e != nil {
					t.Fatal(e)
				}
			}
			idx := slices.Index(plan.args, "-cp")
			if idx < 0 {
				t.Fatal("missing classpath")
			}
			plan.args[idx+1] = fixture
			cmd, e := gameProcess(plan, cp.NativesDir, "fixture-ticket")
			if e != nil {
				t.Fatal(e)
			}
			if out, e := cmd.CombinedOutput(); e != nil || !strings.HasSuffix(string(out), "received") {
				t.Fatal(e, string(out))
			}
		})
	}
}
