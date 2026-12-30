package launcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/oauth2"
)

type exchangeFunc func(*http.Request) (*http.Response, error)

func (f exchangeFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMicrosoftSignIn(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"
	for _, mode := range []string{"approved", "denied", "exchange error", "cancelled", "unconfigured"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var challenge, redirect string
			calls := 0
			browser := func(raw string) error {
				u, e := url.Parse(raw)
				if e != nil {
					t.Fatal(e)
				}
				q := u.Query()
				challenge = q.Get("code_challenge")
				redirect = q.Get("redirect_uri")
				if u.Host != "login.microsoftonline.com" || u.Scheme != "https" || q.Get("code_challenge_method") != "S256" || challenge == "" || q.Get("client_id") != id || q.Get("state") == "" || !strings.HasPrefix(redirect, "http://localhost:") {
					t.Fatal("unexpected authorization request")
				}
				if mode == "cancelled" {
					cancel()
					return nil
				}
				visit := func(s string, status int) {
					res, e := http.Get(redirect + "?" + s)
					if e != nil {
						t.Fatal(e)
					}
					defer res.Body.Close()
					b, _ := io.ReadAll(res.Body)
					if res.StatusCode != status || strings.Contains(string(b), "sensitive") || res.Header.Get("Cache-Control") != "no-store" {
						t.Fatal("callback response")
					}
				}
				visit("state=wrong&code=sensitive", 400)
				state := "state=" + url.QueryEscape(q.Get("state"))
				visit(state+"&code=a&code=b", 400)
				visit(state+"&error=&code=sensitive", 400)
				visit(state+"&error=bad&error=bad", 400)
				visit(state+"&code=sensitive&invalid=%ZZ", 400)
				visit(state+"&code=sensitive&error=denied", 400)
				if mode == "denied" {
					visit(state+"&error=access_denied", 200)
				} else {
					visit(state+"&code=sensitive", 200)
				}
				return nil
			}
			exchange := exchangeFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if e := r.ParseForm(); e != nil {
					t.Fatal(e)
				}
				if r.URL.String() != "https://login.microsoftonline.com/consumers/oauth2/v2.0/token" || r.Form.Get("code") != "sensitive" || r.Form.Get("client_secret") != "" || r.Form.Get("redirect_uri") != redirect || oauth2.S256ChallengeFromVerifier(r.Form.Get("code_verifier")) != challenge {
					t.Fatal("wrong exchange")
				}
				status, body := 200, `{"access_token":"fixture","expires_in":3600,"token_type":"Bearer"}`
				if mode == "exchange error" {
					status = 400
					body = `{"error":"sensitive"}`
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			clientID := id
			if mode == "unconfigured" {
				clientID = ""
			}
			session, e := signInMicrosoft(ctx, clientID, browser, exchange)
			if mode == "approved" {
				if e != nil || session.access != "fixture" || calls != 1 {
					t.Fatal("sign-in failed", e)
				}
			} else if e == nil || strings.Contains(e.Error(), "sensitive") || session.access != "" || ((mode == "exchange error") != (calls == 1)) {
				t.Fatal("unexpected authentication result", e)
			}
		})
	}
}

func TestMicrosoftSessionDiagnostics(t *testing.T) {
	s := microsoftSession{access: "never-print-this"}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		if strings.Contains(fmt.Sprintf(format, s), s.access) {
			t.Fatal("credential in diagnostics")
		}
	}
	raw, e := json.Marshal(s)
	if e != nil || strings.Contains(string(raw), s.access) {
		t.Fatal("credential in json")
	}
}
