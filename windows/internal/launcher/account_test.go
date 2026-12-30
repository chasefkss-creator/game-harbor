package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const (
	accountTestMS = "secret-ms"
	accountTestID = "0123456789abcdef0123456789abcdef"
)

var accountSteps = [...]struct{ url, payload, reply string }{
	{
		"https://user.auth.xboxlive.com/user/authenticate",
		`{"RelyingParty":"http://auth.xboxlive.com","TokenType":"JWT","Properties":{"AuthMethod":"RPS","SiteName":"user.auth.xboxlive.com","RpsTicket":"d=secret-ms"}}`,
		`{"Token":"secret-user","NotAfter":"2999-01-01T00:00:00Z","DisplayClaims":{"xui":[{"uhs":"123456"}]}}`,
	},
	{
		"https://xsts.auth.xboxlive.com/xsts/authorize",
		`{"RelyingParty":"rp://api.minecraftservices.com/","TokenType":"JWT","Properties":{"SandboxId":"RETAIL","UserTokens":["secret-user"]}}`,
		`{"Token":"secret-xsts","NotAfter":"2999-01-01T00:00:00Z","DisplayClaims":{"xui":[{"uhs":"123456"}]}}`,
	},
	{
		"https://api.minecraftservices.com/authentication/login_with_xbox",
		`{"identityToken":"XBL3.0 x=123456;secret-xsts"}`,
		`{"username":"not-the-player","access_token":"secret-game","token_type":"Bearer","expires_in":86400}`,
	},
	{
		"https://api.minecraftservices.com/entitlements/mcstore", "",
		`{"items":[{"name":"game_dungeons"},{"name":"game_minecraft"}]}`,
	},
	{
		"https://api.minecraftservices.com/minecraft/profile", "",
		`{"id":"` + accountTestID + `","name":"Player_1","skins":[]}`,
	},
	{
		"https://api.minecraftservices.com/player/attributes", "",
		`{"privileges":{"multiplayerServer":{"enabled":true}},"banStatus":{"bannedScopes":{}}}`,
	},
}

func TestMinecraftAccount(t *testing.T) {
	for _, license := range []string{"game_minecraft", "product_minecraft"} {
		t.Run(license, func(t *testing.T) {
			calls := 0
			client := exchangeFunc(func(r *http.Request) (*http.Response, error) {
				if calls >= len(accountSteps) {
					t.Fatal("unexpected extra request")
				}
				step := accountSteps[calls]
				if r.URL.String() != step.url || r.Header.Get("Accept") != "application/json" || r.Header.Get("Cache-Control") != "no-store" {
					t.Fatalf("unexpected request at step %d", calls)
				}
				if calls < 2 && r.Header.Get("x-xbl-contract-version") != "1" {
					t.Fatal("missing Xbox contract header")
				}
				calls++
				if step.payload == "" {
					if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer secret-game" || r.Body != nil {
						t.Fatal("unexpected account lookup")
					}
				} else {
					if r.Method != "POST" || r.Header.Get("Authorization") != "" || r.Header.Get("Content-Type") != "application/json" {
						t.Fatal("unexpected exchange headers")
					}
					defer r.Body.Close()
					var got, want any
					raw, err := io.ReadAll(r.Body)
					if err != nil || json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(step.payload), &want) != nil || !reflect.DeepEqual(got, want) {
						t.Fatal("unexpected exchange body")
					}
				}
				reply := strings.ReplaceAll(step.reply, "game_minecraft", license)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
			})
			id, err := minecraftAccount(t.Context(), microsoftSession{access: accountTestMS}, client)
			if err != nil || calls != len(accountSteps) || id != (launchIdentity{name: "Player_1", uuid: accountTestID, accessToken: "secret-game"}) {
				t.Fatal("account exchange failed", err)
			}
		})
	}
}

func TestMinecraftAccountFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		step   int
		status int
		reply  string
	}{
		{"no sign-in", -1, 0, ""},
		{"cancel before sign-in", -1, 0, ""},
		{"transport", 0, 0, ""},
		{"redirect", 0, 307, ""},
		{"expired Xbox user", 0, 200, strings.Replace(accountSteps[0].reply, "2999", "2000", 1)},
		{"missing Xbox claims", 0, 200, `{"Token":"secret-user","NotAfter":"2999-01-01T00:00:00Z"}`},
		{"Xbox family restriction", 1, 401, `{"XErr":2148916238,"Message":"secret","Redirect":"https://example.invalid"}`},
		{"Xbox hash mismatch", 1, 200, strings.Replace(accountSteps[1].reply, "123456", "654321", 1)},
		{"expired XSTS", 1, 200, strings.Replace(accountSteps[1].reply, "2999", "2000", 1)},
		{"unapproved application", 2, 403, `{"error":"secret"}`},
		{"expired login", 2, 200, strings.Replace(accountSteps[2].reply, "86400", "0", 1)},
		{"expiring login", 2, 200, strings.Replace(accountSteps[2].reply, "86400", "90", 1)},
		{"wrong token type", 2, 200, strings.Replace(accountSteps[2].reply, "Bearer", "Basic", 1)},
		{"invalid bearer", 2, 200, strings.Replace(accountSteps[2].reply, "secret-game", `secret\r\n`, 1)},
		{"entitlements forbidden", 3, 403, `{"message":"secret"}`},
		{"no license", 3, 200, `{"items":[]}`},
		{"other license", 3, 200, `{"items":[{"name":"game_minecraft_legends"},{"name":"product_game_pass_pc"}]}`},
		{"oversized", 3, 200, accountSteps[3].reply + strings.Repeat(" ", maxAccountReply)},
		{"trailing data", 3, 200, accountSteps[3].reply + "{}"},
		{"missing profile", 4, 404, `{"errorMessage":"secret"}`},
		{"invalid name", 4, 200, strings.Replace(accountSteps[4].reply, "Player_1", "secret --token", 1)},
		{"zero uuid", 4, 200, strings.Replace(accountSteps[4].reply, accountTestID, strings.Repeat("0", 32), 1)},
		{"expired at lookup", 5, 401, accountSteps[5].reply},
		{"missing ban status", 5, 200, `{"privileges":{"multiplayerServer":{"enabled":true}}}`},
		{"missing permission", 5, 200, `{"banStatus":{"bannedScopes":{}}}`},
		{"restricted", 5, 200, strings.Replace(accountSteps[5].reply, "true", "false", 1)},
		{"banned", 5, 200, strings.Replace(accountSteps[5].reply, "{}", `{"MULTIPLAYER":{"reason":"secret"}}`, 1)},
		{"cancel during lookup", 5, 200, accountSteps[5].reply},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ms := microsoftSession{access: accountTestMS}
			switch tc.name {
			case "no sign-in":
				ms.access = ""
			case "cancel before sign-in":
				cancel()
			}
			calls := 0
			client := exchangeFunc(func(r *http.Request) (*http.Response, error) {
				if r.Body != nil {
					defer r.Body.Close()
				}
				if calls > tc.step {
					t.Fatal("continued after failure")
				}
				n := calls
				calls++
				status, reply := 200, accountSteps[n].reply
				if n == tc.step {
					if tc.status == 0 {
						return nil, errors.New("secret")
					}
					if tc.name == "cancel during lookup" {
						cancel()
					}
					status, reply = tc.status, tc.reply
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://example.invalid/secret"}}, Body: io.NopCloser(strings.NewReader(reply))}, nil
			})
			id, err := minecraftAccount(ctx, ms, client)
			if err == nil || strings.Contains(err.Error(), "secret") || id != (launchIdentity{}) || calls != tc.step+1 {
				t.Fatal("unsafe or unexpected failure")
			}
			if tc.name == "unapproved application" {
				if !strings.Contains(err.Error(), "Mojang approval") || !strings.Contains(err.Error(), "Prism") {
					t.Fatal("missing guidance about possible application approval delay")
				}
			} else if strings.Contains(err.Error(), "Prism") || strings.Contains(err.Error(), "Mojang approval") {
				t.Fatal("unexpected approval guidance")
			}
			if ctx.Err() != nil && !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation not preserved")
			}
		})
	}
}
