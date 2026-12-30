package launcher

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sync/atomic"
	"time"

	"golang.org/x/oauth2"
)

// This is only the Microsoft authorization step. An access token here does
// not establish ownership, a Minecraft profile, or permission to play.
type microsoftSession struct{ access string }

var appIDPattern = regexp.MustCompile("(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

// The application ID must come from our desktop build, never an invite.
// open is the desktop's system-browser opener. No token crosses the dashboard.
func signInMicrosoft(parent context.Context, appID string, open func(string) error, transport http.RoundTripper) (microsoftSession, error) {
	var empty microsoftSession
	if !appIDPattern.MatchString(appID) || appID == "00000000-0000-0000-0000-000000000000" || open == nil {
		return empty, errors.New("Microsoft sign-in is not configured for this build")
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return empty, errors.New("cannot open the local sign-in callback")
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	host := "localhost:" + port
	config := oauth2.Config{
		ClientID: appID, RedirectURL: "http://" + host + "/", Scopes: []string{"XboxLive.signin"},
		Endpoint: oauth2.Endpoint{
			AuthURL:   "https://login.microsoftonline.com/consumers/oauth2/v2.0/authorize",
			TokenURL:  "https://login.microsoftonline.com/consumers/oauth2/v2.0/token",
			AuthStyle: oauth2.AuthStyleInParams,
		},
	}
	state, verifier := rand.Text(), oauth2.GenerateVerifier()
	response := make(chan string, 1)
	var accepted atomic.Bool
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		q, parseErr := url.ParseQuery(r.URL.RawQuery)
		if parseErr != nil || r.Method != "GET" || r.Host != host || r.URL.Path != "/" || len(q["state"]) != 1 || q.Get("state") != state || len(q["code"])+len(q["error"]) != 1 || (q.Get("code") == "" && q.Get("error") == "") {
			http.Error(w, "This sign-in request was not recognized.", http.StatusBadRequest)
			return
		}
		if accepted.CompareAndSwap(false, true) {
			response <- q.Get("code")
			io.WriteString(w, "Return to Game Harbor to check your sign-in. You can close this tab.")
		} else {
			http.Error(w, "Sign-in already returned.", http.StatusConflict)
		}
	})
	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = srv.Serve(listener) }()
	defer srv.Close()
	if open(config.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("prompt", "select_account"))) != nil {
		return empty, errors.New("could not open Microsoft sign-in")
	}
	var code string
	select {
	case <-ctx.Done():
		return empty, ctx.Err()
	case <-stopped:
		return empty, errors.New("local sign-in callback stopped")
	case code = <-response:
	}
	closeCtx, finish := context.WithTimeout(ctx, time.Second)
	_ = srv.Shutdown(closeCtx)
	finish()
	if code == "" {
		return empty, errors.New("Microsoft sign-in was not approved")
	}
	client := &http.Client{Timeout: 30 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t, err := config.Exchange(context.WithValue(ctx, oauth2.HTTPClient, client), code, oauth2.VerifierOption(verifier))
	// Provider errors may contain credentials, request bodies or account data.
	if err != nil || !t.Valid() {
		return empty, errors.New("could not verify Microsoft sign-in")
	}
	return microsoftSession{access: t.AccessToken}, nil
}

// Prevent a future diagnostic print from exposing the bearer credential.
func (microsoftSession) String() string   { return "Microsoft session (credential hidden)" }
func (microsoftSession) GoString() string { return "Microsoft session (credential hidden)" }
