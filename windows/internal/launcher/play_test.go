package launcher

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLaunchDisabled(t *testing.T) {
	old := DirectPlay
	defer func() { DirectPlay = old }()
	DirectPlay = ""
	if Enabled() || Play(context.Background(), PlayRequest{}) == nil {
		t.Fatal("release gate")
	}
}
func TestGameProcess(t *testing.T) {
	t.Setenv("GAME_HARBOR_CURSEFORGE_KEY", "inherited-secret")
	t.Setenv("JDK_JAVA_OPTIONS", "inherited-secret")
	t.Setenv("GITHUB_TOKEN", "inherited-secret")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "inherited-secret")
	t.Setenv("DISPLAY", ":42")
	dir := t.TempDir()
	secret := "private-token"
	for _, main := range []string{launchMainClass, fabricMainClass} {
		c := launchCommand{program: "java", dir: dir, args: []string{"-cp", dir, main, "--accessToken", "FROM_STDIN"}}
		cmd, err := gameProcess(c, dir, secret)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(cmd.Env, " "), "DISPLAY=:42") || strings.Contains(strings.Join(cmd.Args, " "), secret) || strings.Contains(strings.Join(cmd.Env, " "), "inherited-secret") {
			t.Fatal("unsafe process")
		}
		if _, e := gameProcess(c, dir, "bad\nvalue"); e == nil {
			t.Fatal("accepted invalid input")
		}
	}
}
func TestPrivateJavaHandoff(t *testing.T) {
	javac, e := exec.LookPath("javac")
	if e != nil {
		t.Skip("requires a JDK")
	}
	java, e := exec.LookPath("java")
	if e != nil {
		t.Skip("requires Java")
	}
	dir := t.TempDir()
	// An isolated fixture only. Never put a game JAR on this classpath.
	src := filepath.Join(dir, "Main.java")
	if e = os.WriteFile(src, []byte(`package net.minecraft.client.main;
 public class Main {public static void main(String[] args) {
 if(args.length!=4||!args[0].equals("--accessToken")||!args[1].equals("fixture-only")||!args[3].equals("spaces here"))throw new AssertionError();
 System.out.print("received");}}`), 0600); e != nil {
		t.Fatal(e)
	}
	if out, e := exec.Command(javac, "-d", dir, src).CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	cmd, e := gameProcess(launchCommand{program: java, dir: dir, args: []string{"-cp", dir, launchMainClass, "--accessToken", "FROM_STDIN", "--version", "spaces here"}}, dir, "fixture-only")
	if e != nil {
		t.Fatal(e)
	}
	if out, e := cmd.CombinedOutput(); e != nil || string(out) != "received" {
		t.Fatal(e, string(out))
	}
}
func TestLiveFabricPreparation(t *testing.T) {
	cache := os.Getenv("HARBOR_FABRIC_CHECK")
	if cache == "" {
		t.Skip("opt-in live metadata and library downloads")
	}
	for _, v := range []string{"1.16.5", "1.21.4"} {
		t.Run(v, func(t *testing.T) {
			ctx := t.Context()
			c, e := PrepareClient(ctx, cache, v)
			if e != nil {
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
			cmd, e := planArguments(c, cp, java, t.TempDir(), filepath.Join(cache, "assets"), launchIdentity{name: "Fixture", uuid: strings.Repeat("a", 32), accessToken: "FROM_STDIN"}, "127.0.0.1:25565")
			if e != nil {
				t.Fatal(e)
			}
			cmd, e = addFabric(ctx, cache, c, "0.16.14", cmd, http.DefaultTransport)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = gameProcess(cmd, cp.NativesDir, "fixture"); e != nil {
				t.Fatal(e)
			}
		})
	}
}

// Exercise the browser return and exchange together. Even the optional
// full-file run must stop at confirmation without starting Minecraft.
func TestDesktopBeforeApproval(t *testing.T) {
	for _, mode := range []string{"pending", "different account", "ready"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "ready" {
				cache := os.Getenv("HARBOR_FABRIC_CHECK")
				if cache == "" || runtime.GOOS != "linux" {
					t.Skip("opt-in Linux preparation")
				}
				t.Setenv("XDG_CACHE_HOME", filepath.Dir(filepath.Dir(cache)))
				t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			}
			calls := 0
			browser := func(raw string) error {
				u, err := url.Parse(raw)
				if err != nil {
					return err
				}
				q := u.Query()
				if q.Get("client_id") != desktopID {
					t.Fatal("wrong registration")
				}
				resp, e := http.Get(q.Get("redirect_uri") + "?code=fixture&state=" + url.QueryEscape(q.Get("state")))
				if e != nil {
					return e
				}
				return resp.Body.Close()
			}
			auth := exchangeFunc(func(req *http.Request) (*http.Response, error) {
				status := 200
				raw := `{"access_token":"secret-ms","token_type":"Bearer","expires_in":3600}`
				if calls == 0 {
					if req.URL.Host != "login.microsoftonline.com" {
						t.Fatal("unexpected token exchange")
					}
				} else {
					step := accountSteps[calls-1]
					if req.URL.String() != step.url {
						t.Fatal("unexpected account check")
					}
					raw = step.reply
					if calls == 3 && mode == "pending" {
						status = 403
						raw = "secret-error"
					}
				}
				calls++
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(raw))}, nil
			})
			confirmed := false
			r := PlayRequest{Version: "1.21.4", Server: "127.0.0.1:25565", Status: func(s string) {
				if strings.Contains(s, "secret") {
					t.Fatal("leak")
				}
			}, Confirm: func(ctx context.Context, name string) error {
				confirmed = name == "Player_1"
				return context.Canceled
			}}
			r.ExpectedUUID = accountTestID
			if mode == "different account" {
				r.ExpectedUUID = strings.Repeat("b", 32)
			}
			err := playDesktop(t.Context(), r, browser, auth)
			if mode == "different account" {
				if confirmed || calls != 7 || err == nil || !strings.Contains(err.Error(), "another player") {
					t.Fatal("wrong account reached preparation", err)
				}
				return
			}
			if mode == "pending" {
				if err == nil || !strings.Contains(err.Error(), "Prism") || strings.Contains(err.Error(), "secret") || confirmed || calls != 4 {
					t.Fatal("denial handling", err)
				}
			} else if !confirmed || err != context.Canceled {
				t.Fatal("did not reach final confirmation", err)
			}
		})
	}
}

func TestLocalVersions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("AppData", home)
	for _, v := range []string{"1.21.4", "26.4.1", "test"} {
		if err := os.MkdirAll(filepath.Join(home, "GameHarbor", "games", v), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "GameHarbor", "games", "1.12.2"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(LocalVersions(), ","); got != "1.21.4,26.4.1" {
		t.Fatal(got)
	}
}
