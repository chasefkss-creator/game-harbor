package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"gameharbor/windows/internal/minecraft"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	discordTestOrigin = "https://friends.example.org"
	discordTestApp    = "123456789012345678"
	discordTestID     = "234567890123456789"
	discordTestName   = "demo_friend"
	discordTestToken  = `{"scope":"identify","access_token":"unused","refresh_token":"unused","token_type":"Bearer"}`
	discordTestUser   = `{"id":"234567890123456789","username":"demo_friend"}`
)

type discordStub func(*http.Request) (*http.Response, error)

func (f discordStub) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func discordResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://other.example.org/"}}, Body: io.NopCloser(strings.NewReader(body))}
}

// Any request without a stub fails, so no test can reach Discord.
func discordTest(t *testing.T) *discordLogin {
	t.Helper()
	p, err := newDiscordLogin(discordTestOrigin, discordTestApp)
	if err != nil {
		t.Fatal(err)
	}
	p.client.Transport = discordStub(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request to %s", r.URL.Path)
		return nil, errors.New("offline")
	})
	t.Cleanup(p.Close)
	return p
}

func discordVerified(p *discordLogin) {
	p.exchange = func(context.Context, string, string) (string, string, error) {
		return discordTestID, discordTestName, nil
	}
}

func discordBegin(t *testing.T, p *discordLogin, binding string) (authorize url.Values, query, nonce string) {
	t.Helper()
	link, nonce, err := p.Begin(binding)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme+"://"+u.Host+u.Path != "https://discord.com/oauth2/authorize" {
		t.Fatal("wrong authorize address")
	}
	authorize = u.Query()
	return authorize, url.Values{"iss": {discordIssuer}, "code": {"abcdef"}, "state": {authorize.Get("state")}}.Encode(), nonce
}

func TestDiscordPKCEAndConfirm(t *testing.T) {
	p := discordTest(t)
	params, query, nonce := discordBegin(t, p, "profile")
	for key, want := range map[string]string{
		"response_type": "code", "scope": "identify", "prompt": "consent", "client_id": discordTestApp,
		"redirect_uri": discordTestOrigin + "/discord/callback", "code_challenge_method": "S256",
	} {
		if params.Get(key) != want {
			t.Errorf("%s = %q", key, params.Get(key))
		}
	}
	if strings.Contains(params.Encode(), nonce) || strings.Contains(params.Encode(), "profile") {
		t.Error("the nonce or binding reached Discord")
	}
	if p.Preview(nonce) != nil || p.PendingID(nonce) != "" {
		t.Fatal("identity before callback")
	}
	calls := 0
	p.client.Transport = discordStub(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Scheme != "https" || r.URL.Host != "discord.com" {
			t.Errorf("wrong peer %s", r.URL.Host)
		}
		if calls == 2 {
			if r.Method != "GET" || r.URL.Path != "/api/v10/users/@me" || r.Header.Get("Authorization") != "Bearer unused" {
				t.Error("wrong user request")
			}
			return discordResponse(200, discordTestUser), nil
		}
		raw, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(raw))
		sum := sha256.Sum256([]byte(form.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != params.Get("code_challenge") {
			t.Error("verifier does not match the challenge")
		}
		if r.Method != "POST" || r.URL.Path != "/api/v10/oauth2/token" || len(form) != 5 ||
			r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" ||
			form.Get("grant_type") != "authorization_code" || form.Get("code") != "abcdef" ||
			form.Get("client_id") != discordTestApp || form.Get("redirect_uri") != params.Get("redirect_uri") {
			t.Error("wrong token request")
		}
		return discordResponse(200, discordTestToken), nil
	})
	if err := p.callback(query, nonce); err != nil {
		t.Fatal(err)
	}
	preview := p.Preview(nonce)
	if calls != 2 || preview == nil || preview.Name != discordTestName || !preview.Link || preview.Confirmation == "" {
		t.Fatalf("calls %d, preview %+v", calls, preview)
	}
	if p.PendingID(nonce) != discordTestID {
		t.Fatal("missing pending ID")
	}
	if p.callback(query, nonce) == nil {
		t.Fatal("state replay")
	}
	id, name, err := p.Confirm(nonce, "profile", preview.Confirmation)
	if err != nil || id != discordTestID || name != discordTestName {
		t.Fatal(id, name, err)
	}
	if _, _, err = p.Confirm(nonce, "profile", preview.Confirmation); err == nil {
		t.Fatal("confirmation replay")
	}
}

func TestDiscordConfirmMatchesExactly(t *testing.T) {
	p := discordTest(t)
	discordVerified(p)
	for _, c := range []struct {
		binding, other string
		stale, ok      bool
	}{
		{"", "", false, true}, {"one", "one", false, true},
		{"", "one", false, false}, {"one", "", false, false}, {"one", "two", false, false}, {"one", "one", true, false},
	} {
		_, query, nonce := discordBegin(t, p, c.binding)
		if err := p.callback(query, nonce); err != nil {
			t.Fatal(err)
		}
		preview := p.Preview(nonce)
		if preview.Link != (c.binding != "") {
			t.Errorf("%+v: wrong link flag", c)
		}
		proof := preview.Confirmation
		if c.stale {
			proof = discordToken()
		}
		if _, _, err := p.Confirm(nonce, c.other, proof); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
		if p.Preview(nonce) != nil {
			t.Errorf("%+v: flow survived", c)
		}
	}
	_, _, nonce := discordBegin(t, p, "")
	if _, _, err := p.Confirm(nonce, "", ""); err == nil {
		t.Error("confirmed without an identity")
	}
}

func TestDiscordCallbackValidation(t *testing.T) {
	p := discordTest(t)
	p.exchange = func(context.Context, string, string) (string, string, error) {
		t.Error("exchange started")
		return "", "", errors.New("unexpected")
	}
	_, query, nonce := discordBegin(t, p, "")
	_, _, other := discordBegin(t, p, "")
	for _, c := range [][2]string{
		{query, ""}, {query, other}, {query + "&state=wrong", nonce}, {"broken", nonce}, {"", nonce},
		{query + "&flag", nonce}, {query + strings.Repeat("&x=1", 12), nonce}, {query + "&x=" + strings.Repeat("a", 4096), nonce},
	} {
		if p.callback(c[0], c[1]) == nil {
			t.Error("accepted a mismatched callback")
		}
	}
	if p.flows[nonce] == nil || p.flows[nonce].state == "" {
		t.Error("a mismatched callback used up the state")
	}
	for _, change := range []func(url.Values){
		func(v url.Values) { v.Set("error", "access_denied") },
		func(v url.Values) { v.Add("iss", discordIssuer) },
		func(v url.Values) { v.Del("iss") },
		func(v url.Values) { v.Set("iss", "https://discord.com.example.org") },
		func(v url.Values) { v.Add("code", "other") },
		func(v url.Values) { v.Del("code") },
		func(v url.Values) { v.Set("code", "") },
		func(v url.Values) { v.Set("code", "a b") },
		func(v url.Values) { v.Set("code", strings.Repeat("a", 513)) },
	} {
		_, query, nonce := discordBegin(t, p, "")
		values, _ := url.ParseQuery(query)
		change(values)
		if p.callback(values.Encode(), nonce) == nil || p.callback(query, nonce) == nil {
			t.Errorf("accepted %v", values)
		}
	}
}

func TestDiscordLifetime(t *testing.T) {
	p := discordTest(t)
	clock := time.Unix(1000, 0)
	p.now = func() time.Time { return clock }
	discordVerified(p)
	_, query, nonce := discordBegin(t, p, "")
	_, late, lateNonce := discordBegin(t, p, "")
	if err := p.callback(query, nonce); err != nil {
		t.Fatal(err)
	}
	proof := p.Preview(nonce).Confirmation
	clock = clock.Add(discordLifetime)
	if p.Preview(nonce) != nil || p.PendingID(nonce) != "" {
		t.Error("expired preview")
	}
	if _, _, err := p.Confirm(nonce, "", proof); err == nil {
		t.Error("expired confirmation")
	}
	if p.callback(late, lateNonce) == nil {
		t.Error("expired callback")
	}
	_, query, nonce = discordBegin(t, p, "")
	p.exchange = func(context.Context, string, string) (string, string, error) {
		clock = clock.Add(discordLifetime)
		return discordTestID, discordTestName, nil
	}
	if p.callback(query, nonce) == nil || p.PendingID(nonce) != "" {
		t.Error("expired during the exchange")
	}
}

func TestDiscordCancelDuringExchange(t *testing.T) {
	for _, end := range []func(*discordLogin, string){
		func(p *discordLogin, nonce string) { p.Cancel(nonce) },
		func(p *discordLogin, _ string) { p.Close() },
	} {
		p := discordTest(t)
		_, query, nonce := discordBegin(t, p, "")
		p.exchange = func(context.Context, string, string) (string, string, error) {
			if p.callback(query, nonce) == nil {
				t.Error("concurrent state replay")
			}
			end(p, nonce)
			return discordTestID, discordTestName, nil
		}
		if p.callback(query, nonce) == nil || p.PendingID(nonce) != "" {
			t.Error("an ended flow kept its identity")
		}
	}
}

func TestDiscordLimits(t *testing.T) {
	p := discordTest(t)
	for range discordMaxFlows {
		discordBegin(t, p, "")
	}
	if _, _, err := p.Begin(""); err == nil {
		t.Error("too many flows")
	}
	p = discordTest(t)
	started, release, done := make(chan bool), make(chan bool), make(chan error)
	p.exchange = func(context.Context, string, string) (string, string, error) {
		started <- true
		<-release
		return discordTestID, discordTestName, nil
	}
	for range discordExchanges {
		_, query, nonce := discordBegin(t, p, "")
		go func() { done <- p.callback(query, nonce) }()
		<-started
	}
	_, query, nonce := discordBegin(t, p, "")
	if p.callback(query, nonce) == nil {
		t.Error("too many exchanges")
	}
	close(release)
	for range discordExchanges {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if len(p.slots) != 0 {
		t.Error("exchange slot leaked")
	}
}

func TestDiscordProviderFailures(t *testing.T) {
	type reply struct {
		status int
		body   string
	}
	token := reply{200, discordTestToken}
	cases := [][]reply{
		{{302, ""}}, {{429, "{}"}}, {{200, "?"}}, {{200, "[]"}}, {{200, "null"}}, {{200, strings.Repeat(" ", discordMaxReply+1)}},
		{{200, strings.Replace(discordTestToken, `"identify"`, `"identify email"`, 1)}},
		{{200, strings.Replace(discordTestToken, `"Bearer"`, `"basic"`, 1)}},
		{{200, strings.Replace(discordTestToken, `"access_token":"unused"`, `"access_token":"x\r\ny"`, 1)}},
		{{200, strings.Replace(discordTestToken, `"access_token":"unused"`, `"access_token":""`, 1)}},
		{token, {307, ""}}, {token, {403, "{}"}}, {token, {200, "{}"}},
	}
	for _, user := range []string{
		`{"id":1,"username":"x"}`, `{"id":"0","username":"x"}`, `{"id":"18446744073709551616","username":"x"}`,
		`{"ID":"234567890123456789","username":"x"}`,
		`{"id":"234567890123456789","username":""}`, `{"id":"234567890123456789","username":" "}`,
		`{"id":"234567890123456789","username":"x\n"}`, `{"id":"234567890123456789","username":"x\u202e"}`,
		`{"id":"234567890123456789","username":"\ud800"}`,
		`{"id":"234567890123456789","username":"` + strings.Repeat("x", 65) + `"}`,
		`{"id":"234567890123456789","username":"x","bot":true}`, `{"id":"234567890123456789","username":"x","system":true}`,
	} {
		cases = append(cases, []reply{token, {200, user}})
	}
	for i, replies := range cases {
		p := discordTest(t)
		calls := 0
		p.client.Transport = discordStub(func(r *http.Request) (*http.Response, error) {
			if calls >= len(replies) {
				t.Errorf("case %d: extra request to %s", i, r.URL)
				return nil, errors.New("offline")
			}
			next := replies[calls]
			calls++
			return discordResponse(next.status, next.body), nil
		})
		_, query, nonce := discordBegin(t, p, "")
		if err := p.callback(query, nonce); !errors.Is(err, errDiscordUnavailable) {
			t.Errorf("case %d: %v", i, err)
		}
		if calls != len(replies) || p.PendingID(nonce) != "" {
			t.Errorf("case %d: %d requests", i, calls)
		}
	}
	p := discordTest(t)
	p.client.Transport = discordStub(func(*http.Request) (*http.Response, error) { return nil, errors.New("private") })
	_, query, nonce := discordBegin(t, p, "")
	if err := p.callback(query, nonce); !errors.Is(err, errDiscordUnavailable) || strings.Contains(err.Error(), "private") {
		t.Error("provider detail leaked")
	}
}

func TestDiscordConfig(t *testing.T) {
	home := t.TempDir()
	if p, err := loadDiscord(home); p != nil || err != nil {
		t.Fatal("not opt-in", err)
	}
	if v, err := startDiscord(&app{home: home}); v != nil || err != nil {
		t.Fatal("expected a literal nil provider", err)
	}
	path := filepath.Join(home, "discord.json")
	good := fmt.Sprintf(`{"origin":%q,"client_id":%q}`, discordTestOrigin, discordTestApp)
	for _, body := range []string{good, "\xef\xbb\xbf" + good} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if p, err := loadDiscord(home); err != nil || p.Origin() != discordTestOrigin {
			t.Fatal(err)
		}
	}
	bad := []string{"", "[]", "null", good + good, strings.Repeat(" ", 2049) + good,
		strings.Replace(good, "origin", "Origin", 1), strings.Replace(good, "}", `,"client_secret":"no"}`, 1),
		strings.Replace(good, `"`+discordTestApp+`"`, discordTestApp, 1)}
	for _, origin := range []string{"http://friends.example.org", "https://localhost", "https://192.168.1.2", "https://abc.lan",
		"https://Friends.example.org", discordTestOrigin + ".local", discordTestOrigin + "/", discordTestOrigin + "?x",
		discordTestOrigin + "#", discordTestOrigin + ":443", discordTestOrigin + "@wrong.example.org", discordTestOrigin + `\n`} {
		bad = append(bad, `{"origin":"`+origin+`","client_id":"`+discordTestApp+`"}`)
	}
	for _, id := range []string{"0", "18446744073709551616", "+2", "", "abc"} {
		bad = append(bad, `{"origin":"`+discordTestOrigin+`","client_id":"`+id+`"}`)
	}
	for _, body := range bad {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if v, err := startDiscord(&app{home: home}); v != nil || !errors.Is(err, errDiscordConfig) {
			t.Errorf("accepted %.120q", body)
		}
	}
}

func TestDiscordListenerRestarts(t *testing.T) {
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	old := discordAddress
	discordAddress = busy.Addr().String()
	defer func() { discordAddress = old }()
	a := &app{home: t.TempDir(), host: minecraft.New()}
	body := fmt.Sprintf(`{"origin":%q,"client_id":%q}`, discordTestOrigin, discordTestApp)
	if err = os.WriteFile(filepath.Join(a.home, "discord.json"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if v, err := startDiscord(a); v != nil || !errors.Is(err, errDiscordPort) {
		t.Fatal("port conflict", err)
	}
	busy.Close()
	// Close can run before Serve registers the listener.
	for range 20 {
		a.gate.Lock()
		v, err := startDiscord(a)
		if err != nil {
			a.gate.Unlock()
			t.Fatal(err)
		}
		v.Close()
		a.gate.Unlock()
		if _, _, err = v.Begin(""); err == nil {
			t.Fatal("began after close")
		}
	}
	v, err := startDiscord(a)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	r, _ := http.NewRequest("GET", "http://"+discordAddress+"/friends", nil)
	r.Host = "friends.example.org"
	r.Header.Set("X-Forwarded-Proto", "https")
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if page, _ := io.ReadAll(res.Body); res.StatusCode != 200 || string(page) != discordPage {
		t.Fatal(res.Status)
	}
}

// discordCall sends what the reverse proxy would forward. edit can change it.
func discordCall(p *discordLogin, method, path, body string, edit func(*http.Request)) *httptest.ResponseRecorder {
	var content io.Reader
	if body != "" {
		content = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, path, content)
	r.Host, r.RemoteAddr = "friends.example.org", "127.0.0.1:50000"
	r.Header.Set("X-Forwarded-Proto", "https")
	if method == "POST" {
		r.Header.Set("Origin", discordTestOrigin)
		r.Header.Set("Content-Type", "application/json")
	}
	if edit != nil {
		edit(r)
	}
	w := httptest.NewRecorder()
	p.serve(w, r)
	return w
}

func TestDiscordHTTPBoundary(t *testing.T) {
	p := discordTest(t)
	calls := 0
	p.portal = func(string, string, []byte) (portalReply, error) {
		calls++
		return portalReply{Data: map[string]any{"ok": true}}, nil
	}
	const api = "/api/people"
	header := func(name string, values ...string) func(*http.Request) {
		return func(r *http.Request) { r.Header[name] = values }
	}
	for _, c := range []struct {
		method, path, body string
		edit               func(*http.Request)
		want               int
	}{
		{"GET", "/", "", nil, 200},
		{"GET", "/friends", "", nil, 200},
		{"GET", api, "", nil, 200},
		{"POST", api, "{}", nil, 200},
		{"POST", api, strings.Repeat("x", discordMaxBody), nil, 200},
		{"POST", api, "{}", header("Content-Type", "application/json; charset=utf-8"), 200},
		{"POST", "/friends", "{}", nil, 404},
		{"POST", discordCallback, "{}", nil, 404},
		{"HEAD", "/friends", "", nil, 404},
		{"PUT", api, "{}", nil, 404},
		{"GET", "/friends/", "", nil, 404},
		{"GET", "/%66riends", "", nil, 404},
		{"GET", "/api/harbor", "", nil, 404},
		{"GET", "/friends", "", func(r *http.Request) { r.Host = "localhost" }, 403},
		{"GET", "/friends", "", func(r *http.Request) { r.Host += ":443" }, 403},
		{"GET", "/friends", "", func(r *http.Request) { r.RemoteAddr = "192.168.1.2:50000" }, 403},
		{"GET", "/friends", "", func(r *http.Request) { r.RemoteAddr = "127.0.0.2:50000" }, 403},
		{"GET", "/friends", "", header("X-Forwarded-Proto"), 403},
		{"GET", "/friends", "", header("X-Forwarded-Proto", "http"), 403},
		{"GET", "/friends", "", header("X-Forwarded-Proto", "https", "https"), 403},
		{"POST", api, "{}", header("Origin"), 403},
		{"POST", api, "{}", header("Origin", "https://other.example.org"), 403},
		{"POST", api, "{}", header("Origin", discordTestOrigin, discordTestOrigin), 403},
		{"POST", api, "{}", header("Content-Type", "text/plain"), 403},
		{"POST", api, "{}", func(r *http.Request) { r.ContentLength, r.TransferEncoding = -1, []string{"chunked"} }, 403},
		{"POST", api, "", nil, 400},
		{"POST", api, strings.Repeat("x", discordMaxBody+1), nil, 400},
	} {
		before := calls
		w := discordCall(p, c.method, c.path, c.body, c.edit)
		if w.Code != c.want {
			t.Errorf("%s %s (%d bytes): %d, want %d", c.method, c.path, len(c.body), w.Code, c.want)
		}
		if reached := calls != before; reached != (c.path == api && c.want == 200) {
			t.Errorf("%s %s: account side reached = %v", c.method, c.path, reached)
		}
		for name, want := range map[string]string{"Cache-Control": "no-store", "Referrer-Policy": "no-referrer",
			"X-Content-Type-Options": "nosniff", "Content-Security-Policy": discordCSP} {
			if w.Header().Get(name) != want {
				t.Errorf("%s %s: missing %s", c.method, c.path, name)
			}
		}
	}
	p.Close()
	before := calls
	if w := discordCall(p, "GET", api, "", nil); w.Code != 400 || calls != before {
		t.Error("served accounts after close")
	}
}

func TestDiscordCookiesAndErrors(t *testing.T) {
	p := discordTest(t)
	var reply portalReply
	var fail error
	var session, nonce string
	var body []byte
	p.portal = func(s, n string, b []byte) (portalReply, error) {
		// The account side calls back into the provider, so p.mu must be free.
		p.Preview(n)
		session, nonce, body = s, n, b
		return reply, fail
	}
	set, blank := "value", ""
	for _, c := range []struct {
		session, nonce *string
		want           []string
	}{
		{nil, nil, nil},
		{&set, nil, []string{"__Host-gh_profile=value; Path=/; Max-Age=900; HttpOnly; Secure; SameSite=Strict"}},
		{nil, &set, []string{"__Host-gh_discord=value; Path=/; Max-Age=300; HttpOnly; Secure; SameSite=Lax"}},
		{&blank, &blank, []string{"__Host-gh_profile=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Strict",
			"__Host-gh_discord=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax"}},
	} {
		reply = portalReply{Data: map[string]any{"ok": true}, Session: c.session, Nonce: c.nonce}
		got := discordCall(p, "POST", "/api/people", `{ "action":"x"}`, func(r *http.Request) {
			r.Header.Set("Cookie", "__Host-gh_profile=one; __Host-gh_discord=two")
		}).Header().Values("Set-Cookie")
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("cookies %q", got)
		}
		if session != "one" || nonce != "two" || string(body) != `{ "action":"x"}` {
			t.Error("request changed on the way to the account side")
		}
	}
	discordCall(p, "GET", "/api/people", "", func(r *http.Request) {
		r.Header.Set("Cookie", "__Host-gh_profile=one; __Host-gh_profile=two")
	})
	if session != "" || nonce != "" || body != nil {
		t.Error("expected empty cookies and a nil body")
	}
	reply = portalReply{Session: &set, Nonce: &set}
	for _, c := range []struct {
		err  error
		code int
	}{{errors.New("Try again."), 400}, {fmt.Errorf("Not allowed: %w", errAccountDenied), 403}} {
		fail = c.err
		w := discordCall(p, "POST", "/api/people", "{}", nil)
		var data map[string]string
		if json.Unmarshal(w.Body.Bytes(), &data) != nil || w.Code != c.code || data["error"] != c.err.Error() || len(w.Header().Values("Set-Cookie")) != 0 {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	}
}

func TestDiscordCallbackPage(t *testing.T) {
	p := discordTest(t)
	discordVerified(p)
	p.portal = func(string, string, []byte) (portalReply, error) {
		t.Error("the callback reached the account side")
		return portalReply{}, nil
	}
	w := discordCall(p, "GET", discordCallback+"?state=PRIVATE&code=PRIVATE", "", nil)
	if w.Code != 400 || w.Body.String() != discordFailed {
		t.Error("expected the fixed failure page")
	}
	_, query, nonce := discordBegin(t, p, "")
	w = discordCall(p, "GET", discordCallback+"?"+query, "", func(r *http.Request) {
		r.Header.Set("Cookie", "__Host-gh_discord="+nonce)
	})
	if w.Code != 303 || w.Header().Get("Location") != "/friends" || len(w.Header().Values("Set-Cookie")) != 0 || w.Body.Len() != 0 {
		t.Error("expected a plain redirect without a session", w.Code)
	}
	if p.PendingID(nonce) != discordTestID {
		t.Error("identity was not staged")
	}
}

// Uses the real account side. An unlinked Discord account must not gain a session.
func TestDiscordWithAccounts(t *testing.T) {
	a := &app{home: t.TempDir(), host: minecraft.New()}
	p := discordTest(t)
	discordVerified(p)
	p.portal = a.accountPortal
	a.night.loaded = true
	a.night.url = "http://127.0.0.1:18880"
	a.night.discord = p

	cookie := ""
	call := func(method, path, body string, want int) (map[string]any, *httptest.ResponseRecorder) {
		t.Helper()
		w := discordCall(p, method, path, body, func(r *http.Request) {
			if cookie != "" {
				r.Header.Set("Cookie", cookie)
			}
		})
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		var data map[string]any
		json.Unmarshal(w.Body.Bytes(), &data)
		return data, w
	}
	const api = "/api/people"
	data, _ := call("GET", api, "", 200)
	if data["me"] != nil || data["confirmation"] != nil {
		t.Fatal("expected a signed-out browser")
	}
	data, w := call("POST", api, `{"action":"discord"}`, 200)
	link, _ := data["url"].(string)
	u, err := url.Parse(link)
	if err != nil || u.Host != "discord.com" {
		t.Fatal("missing Discord link")
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "__Host-gh_discord" {
			cookie = c.Name + "=" + c.Value
		}
	}
	if cookie == "" {
		t.Fatal("missing nonce cookie")
	}
	query := url.Values{"iss": {discordIssuer}, "code": {"abcdef"}, "state": {u.Query().Get("state")}}
	call("GET", discordCallback+"?"+query.Encode(), "", 303)
	data, w = call("GET", api, "", 200)
	pending, _ := data["confirmation"].(map[string]any)
	if pending["name"] != discordTestName || pending["link"] != false || pending["harbor"] != "" {
		t.Fatalf("confirmation %v", pending)
	}
	if strings.Contains(w.Body.String(), discordTestID) {
		t.Fatal("the Discord ID reached the browser")
	}
	body, _ := json.Marshal(map[string]any{"action": "confirm", "confirmation": pending["confirmation"]})
	_, w = call("POST", api, string(body), 400)
	if len(w.Header().Values("Set-Cookie")) != 0 {
		t.Fatal("an unlinked account received a cookie")
	}
	data, _ = call("GET", api, "", 200)
	if data["confirmation"] != nil {
		t.Fatal("confirmation was reusable")
	}

	// The same Discord account can sign in once a saved profile is linked to it.
	a.night.Plans = []nightPlan{{ID: "open", Guests: []nightGuest{{Name: "Sam_1", Until: time.Now().Add(time.Hour).Unix(),
		Profile: &nightProfile{ID: "sam", DiscordID: discordTestID, Discord: discordTestName}}}}}
	_, query2, nonce := discordBegin(t, p, "")
	cookie = "__Host-gh_discord=" + nonce
	call("GET", discordCallback+"?"+query2, "", 303)
	data, _ = call("GET", api, "", 200)
	pending, _ = data["confirmation"].(map[string]any)
	if data["me"] != nil || pending["harbor"] != "Sam_1" {
		t.Fatal("the callback signed in, or the linked profile is missing", data)
	}
	body, _ = json.Marshal(map[string]any{"action": "confirm", "confirmation": pending["confirmation"]})
	_, w = call("POST", api, string(body), 200)
	cookie = ""
	for _, c := range w.Result().Cookies() {
		if c.Name == "__Host-gh_profile" {
			cookie = c.Name + "=" + c.Value
		}
	}
	data, _ = call("GET", api, "", 200)
	me, _ := data["me"].(map[string]any)
	if me["name"] != "Sam_1" || me["discord"] != discordTestName {
		t.Fatal("not signed in", data)
	}
	data, _ = call("POST", api, `{"action":"home"}`, 200)
	home, _ := data["url"].(string)
	code, _ := data["code"].(string)
	if !strings.HasPrefix(home, a.night.url+"/") || len(code) != 6 || strings.Contains(home, code) || data["name"] != "Sam_1" {
		t.Fatal("wrong home link")
	}
}

func TestDiscordPage(t *testing.T) {
	for _, want := range []string{"history.replaceState", "textContent", "#connect="} {
		if !strings.Contains(discordPage, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, bad := range []string{"innerHTML", "insertAdjacentHTML", "document.write", "localStorage", "src="} {
		if strings.Contains(discordPage, bad) {
			t.Errorf("unexpected %s", bad)
		}
	}
}
