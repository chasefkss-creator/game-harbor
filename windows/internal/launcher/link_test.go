package launcher

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const linkTestDashed = "01234567-89ab-cdef-0123-456789abcdef"

func TestReviewLinkDisabled(t *testing.T) {
	old := DirectPlay
	defer func() { DirectPlay = old }()
	DirectPlay = ""
	if profile, err := ReviewLink(t.Context()); err == nil || profile != (LinkProfile{}) {
		t.Fatal("release gate")
	}
}

func TestReviewLink(t *testing.T) {
	for _, tc := range []struct {
		name  string
		calls int // Microsoft's token exchange, then accountSteps
		want  error
	}{
		{"plain", 7, nil},
		{"dashed", 7, nil},
		{"browser failed", 0, nil},
		{"denied", 0, nil},
		{"cancelled in browser", 0, context.Canceled},
		{"cancelled in exchange", 1, context.Canceled},
		{"awaiting approval", 4, nil},
		{"unlicensed", 5, nil},
		{"restricted", 7, nil},
		{"cancelled at the end", 7, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			browser := func(raw string) error {
				u, err := url.Parse(raw)
				if err != nil {
					return err
				}
				q := u.Query()
				if q.Get("client_id") != desktopID || q.Get("prompt") != "select_account" {
					t.Error("wrong sign-in request")
				}
				answer := "&code=fixture"
				switch tc.name {
				case "browser failed":
					return errors.New("secret")
				case "cancelled in browser":
					cancel()
					return nil
				case "denied":
					answer = "&error=access_denied"
				}
				res, err := http.Get(q.Get("redirect_uri") + "?state=" + url.QueryEscape(q.Get("state")) + answer)
				if err != nil {
					return err
				}
				return res.Body.Close()
			}
			calls := 0
			auth := exchangeFunc(func(r *http.Request) (*http.Response, error) {
				if r.Body != nil {
					defer r.Body.Close()
				}
				n := calls
				calls++
				if n >= tc.calls {
					t.Error("continued after the review should have ended")
					return nil, errors.New("secret")
				}
				status, reply := 200, `{"access_token":"secret-ms","token_type":"Bearer","expires_in":3600}`
				if n == 0 {
					if r.URL.Host != "login.microsoftonline.com" {
						t.Error("unexpected token exchange")
					}
				} else {
					step := accountSteps[n-1]
					if r.URL.String() != step.url {
						t.Error("unexpected account check")
					}
					reply = step.reply
				}
				switch {
				case tc.name == "cancelled in exchange", tc.name == "cancelled at the end" && n == 6:
					cancel()
				case tc.name == "awaiting approval" && n == 3:
					status, reply = 403, `{"error":"secret"}`
				case tc.name == "unlicensed" && n == 4:
					reply = `{"items":[]}`
				case tc.name == "dashed" && n == 5:
					reply = strings.Replace(reply, accountTestID, strings.ToUpper(linkTestDashed), 1)
				case tc.name == "restricted" && n == 6:
					reply = strings.Replace(reply, "true", "false", 1)
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(reply))}, nil
			})

			profile, err := reviewLink(ctx, browser, auth)
			if calls != tc.calls {
				t.Fatalf("made %d requests, want %d", calls, tc.calls)
			}
			if tc.name == "plain" || tc.name == "dashed" {
				if err != nil || profile != (LinkProfile{UUID: accountTestID, Name: "Player_1"}) {
					t.Fatal("review failed", err)
				}
				return
			}
			if err == nil || profile != (LinkProfile{}) || strings.Contains(err.Error(), "secret") {
				t.Fatal("unsafe or unexpected result")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatal("cancellation not preserved", err)
			}
		})
	}
}

func TestCheckLinkedPlayer(t *testing.T) {
	const other = "fedcba9876543210fedcba9876543210"
	for _, tc := range []struct {
		name, expected, player string
		ok                     bool
	}{
		{"unlinked", "", accountTestID, true},
		{"same", accountTestID, accountTestID, true},
		{"dashed link", linkTestDashed, accountTestID, true},
		{"dashed player", accountTestID, linkTestDashed, true},
		{"uppercase link", strings.ToUpper(linkTestDashed), accountTestID, true},
		{"other account", other, accountTestID, false},
		{"blank link", " ", accountTestID, false},
		{"padded link", accountTestID + "\n", accountTestID, false},
		{"short link", accountTestID[1:], accountTestID, false},
		{"name as link", "Player_1", accountTestID, false},
		{"zero link", strings.Repeat("0", 32), strings.Repeat("0", 32), false},
		{"missing player", accountTestID, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkLinkedPlayer(tc.expected, launchIdentity{name: "Player_1", uuid: tc.player, accessToken: "secret-game"})
			if (err == nil) != tc.ok {
				t.Fatal("unexpected decision", err)
			}
			if err != nil && (strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), accountTestID)) {
				t.Fatal("private details in the error")
			}
		})
	}
}
