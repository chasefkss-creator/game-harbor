package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Optional Discord identity check, served only to a local HTTPS reverse proxy.
// A callback stages an identity for one browser. accounts_windows.go owns every
// session and linking decision.

//go:embed discord.html
var discordPage string

const (
	discordIssuer    = "https://discord.com"
	discordCallback  = "/discord/callback"
	discordLifetime  = 300 * time.Second
	discordMaxFlows  = 128
	discordExchanges = 4
	discordMaxBody   = 32768
	discordMaxReply  = 65536
	discordCSP       = "default-src 'none'; connect-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
	discordFailed    = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Game Harbor</title><p>Sign-in expired or was cancelled. <a href="/friends">Return to Friends</a></p></html>`
)

var (
	discordAddress = "127.0.0.1:8799" // Tests use a free port.

	errDiscordExpired     = errors.New("This sign-in expired or changed. Start again in the same browser.")
	errDiscordUnavailable = errors.New("Discord couldn't verify your account. Try again or ask for a new invitation.")
	errDiscordCancelled   = errors.New("Discord sign-in was cancelled or invalid. Please try again.")
	errDiscordBusy        = errors.New("Discord sign-in is busy. Please try again in a few minutes.")
	errDiscordConfig      = errors.New("Check the origin and client ID in the Game Harbor discord.json settings.")
	errDiscordPort        = errors.New("Could not listen on 127.0.0.1:8799. Close the app using that port, then turn home sharing on again.")

	discordSnowflake = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	discordCode      = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,512}$`)
	discordBearer    = regexp.MustCompile(`^[-a-zA-Z0-9._~+/]+=*$`) // Length is checked separately.
	discordHost      = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
)

func init() { startDiscord = startDiscordLogin }

type discordFlow struct {
	expires                  time.Time
	binding, state, verifier string
	id, name, confirmation   string
}

type discordLogin struct {
	origin, clientID string
	portal           func(session, nonce string, body []byte) (portalReply, error)
	exchange         func(ctx context.Context, code, verifier string) (id, name string, err error)
	client           *http.Client
	now              func() time.Time
	slots            chan struct{}
	ctx              context.Context
	stop             context.CancelFunc
	server           *http.Server
	listener         net.Listener

	mu     sync.Mutex // Guards the fields below. Never held during I/O or a portal call.
	flows  map[string]*discordFlow
	closed bool
}

// Called with a.gate held. A missing config means the feature is off.
func startDiscordLogin(a *app) (discordProvider, error) {
	p, err := loadDiscord(a.home)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, nil
	}
	p.portal = a.accountPortal
	l, err := net.Listen("tcp4", discordAddress)
	if err != nil {
		p.stop()
		return nil, errDiscordPort
	}
	p.listener = l
	p.server = &http.Server{
		Handler:                      http.HandlerFunc(p.serve),
		ReadTimeout:                  15 * time.Second,
		WriteTimeout:                 120 * time.Second,
		IdleTimeout:                  15 * time.Second,
		MaxHeaderBytes:               16384,
		DisableGeneralOptionsHandler: true,
		ErrorLog:                     log.New(io.Discard, "", 0),
	}
	go p.server.Serve(l)
	return p, nil
}

func loadDiscord(home string) (*discordLogin, error) {
	path := filepath.Join(home, "discord.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, errDiscordConfig
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errDiscordConfig
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 2049))
	if err != nil || len(raw) > 2048 {
		return nil, errDiscordConfig
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")) // Some Windows editors add a BOM.
	// A map keeps the key names exact. Struct decoding ignores case.
	var settings map[string]any
	if json.Unmarshal(raw, &settings) != nil || len(settings) != 2 {
		return nil, errDiscordConfig
	}
	origin, ok := settings["origin"].(string)
	id, ok2 := settings["client_id"].(string)
	if !ok || !ok2 {
		return nil, errDiscordConfig
	}
	return newDiscordLogin(origin, id)
}

func newDiscordLogin(origin, clientID string) (*discordLogin, error) {
	host, secure := strings.CutPrefix(origin, "https://")
	if !secure || !discordPublicName(host) || !discordID(clientID) {
		return nil, errDiscordConfig
	}
	p := &discordLogin{
		origin:   origin,
		clientID: clientID,
		now:      time.Now,
		slots:    make(chan struct{}, discordExchanges),
		flows:    map[string]*discordFlow{},
		client: &http.Client{
			Timeout: 6 * time.Second,
			// No Proxy: environment settings must not reroute the exchange.
			Transport: &http.Transport{
				DisableKeepAlives:  true,
				DisableCompression: true,
				TLSClientConfig:    &tls.Config{MinVersion: tls.VersionTLS12},
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	p.exchange = p.identity
	p.ctx, p.stop = context.WithCancel(context.Background())
	return p, nil
}

func discordPublicName(host string) bool {
	for _, suffix := range []string{".local", ".lan", ".home", ".internal", ".localhost", ".arpa"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return len(host) <= 253 && discordHost.MatchString(host)
}

func discordID(value string) bool {
	_, err := strconv.ParseUint(value, 10, 64)
	return err == nil && discordSnowflake.MatchString(value)
}

func discordToken() string {
	var b [32]byte
	rand.Read(b[:]) // Never returns an error since Go 1.24.
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (p *discordLogin) redirectURI() string { return p.origin + discordCallback }

// expire needs p.mu.
func (p *discordLogin) expire() {
	now := p.now()
	for nonce, flow := range p.flows {
		if !now.Before(flow.expires) {
			delete(p.flows, nonce)
		}
	}
}

func (p *discordLogin) Origin() string { return p.origin }

func (p *discordLogin) Begin(binding string) (string, string, error) {
	nonce, state, verifier := discordToken(), discordToken(), discordToken()
	challenge := sha256.Sum256([]byte(verifier))
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return "", "", errDiscordExpired
	}
	p.expire()
	if len(p.flows) >= discordMaxFlows {
		return "", "", errDiscordBusy
	}
	p.flows[nonce] = &discordFlow{expires: p.now().Add(discordLifetime), binding: binding, state: state, verifier: verifier}
	q := url.Values{
		"response_type":         {"code"},
		"scope":                 {"identify"},
		"prompt":                {"consent"},
		"client_id":             {p.clientID},
		"redirect_uri":          {p.redirectURI()},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	return discordIssuer + "/oauth2/authorize?" + q.Encode(), nonce, nil
}

func (p *discordLogin) Cancel(nonce string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.flows, nonce)
}

func (p *discordLogin) Preview(nonce string) *discordPreview {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	flow := p.flows[nonce]
	if flow == nil || flow.id == "" {
		return nil
	}
	return &discordPreview{Name: flow.name, Link: flow.binding != "", Confirmation: flow.confirmation}
}

func (p *discordLogin) PendingID(nonce string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	if flow := p.flows[nonce]; flow != nil {
		return flow.id
	}
	return ""
}

func (p *discordLogin) Confirm(nonce, binding, confirmation string) (string, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	flow := p.flows[nonce]
	delete(p.flows, nonce)
	if flow == nil || flow.id == "" || flow.binding != binding ||
		subtle.ConstantTimeCompare([]byte(flow.confirmation), []byte(confirmation)) != 1 {
		return "", "", errDiscordExpired
	}
	return flow.id, flow.name, nil
}

// Close runs with a.gate held, so it must not wait for handlers.
func (p *discordLogin) Close() {
	p.mu.Lock()
	p.closed = true
	clear(p.flows)
	p.mu.Unlock()
	p.stop()
	// Serve may not have registered the listener yet. Close it directly as well.
	if p.listener != nil {
		p.listener.Close()
	}
	if p.server != nil {
		p.server.Close()
	}
}

// callback consumes a matching state once. Provider I/O happens outside the lock.
func (p *discordLogin) callback(query, nonce string) error {
	params, err := discordQuery(query)
	if err != nil {
		return err
	}
	flow, verifier, err := p.reserve(params, nonce)
	if err != nil {
		return err
	}
	defer func() { <-p.slots }()
	id, name, err := p.exchange(p.ctx, params["code"][0], verifier)

	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	if p.flows[nonce] != flow { // Cancelled, expired or closed while waiting.
		return errDiscordExpired
	}
	if err != nil || id == "" {
		delete(p.flows, nonce)
		return errDiscordUnavailable
	}
	flow.id, flow.name, flow.confirmation = id, name, discordToken()
	return nil
}

func discordQuery(query string) (url.Values, error) {
	if len(query) > 4096 {
		return nil, errDiscordExpired
	}
	fields := strings.Split(query, "&")
	if len(fields) > 12 {
		return nil, errDiscordExpired
	}
	for _, field := range fields {
		if !strings.Contains(field, "=") {
			return nil, errDiscordExpired
		}
	}
	params, err := url.ParseQuery(query)
	if err != nil {
		return nil, errDiscordExpired
	}
	return params, nil
}

// reserve takes one exchange slot on success. Cancel can still remove the flow.
func (p *discordLogin) reserve(params url.Values, nonce string) (*discordFlow, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	flow := p.flows[nonce]
	state := params["state"]
	if flow == nil || flow.state == "" || len(state) != 1 ||
		subtle.ConstantTimeCompare([]byte(state[0]), []byte(flow.state)) != 1 {
		return nil, "", errDiscordExpired
	}
	verifier := flow.verifier
	flow.state, flow.verifier = "", ""
	iss, code := params["iss"], params["code"]
	if params.Has("error") || len(iss) != 1 || iss[0] != discordIssuer || len(code) != 1 || !discordCode.MatchString(code[0]) {
		delete(p.flows, nonce)
		return nil, "", errDiscordCancelled
	}
	select {
	case p.slots <- struct{}{}:
		return flow, verifier, nil
	default:
		delete(p.flows, nonce)
		return nil, "", errDiscordUnavailable
	}
}

// identity returns one fixed error so provider details never reach a page or log.
func (p *discordLogin) identity(ctx context.Context, code, verifier string) (string, string, error) {
	tokens, err := p.request(ctx, "oauth2/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {p.clientID},
		"redirect_uri":  {p.redirectURI()},
		"code_verifier": {verifier},
	}, "")
	if err != nil {
		return "", "", errDiscordUnavailable
	}
	bearer, _ := tokens["access_token"].(string)
	kind, _ := tokens["token_type"].(string)
	scope, _ := tokens["scope"].(string)
	if !strings.EqualFold(kind, "bearer") || scope != "identify" || len(bearer) > 2048 || !discordBearer.MatchString(bearer) {
		return "", "", errDiscordUnavailable
	}
	profile, err := p.request(ctx, "users/@me", nil, bearer)
	if err != nil {
		return "", "", errDiscordUnavailable
	}
	id, _ := profile["id"].(string)
	name, _ := profile["username"].(string)
	if !discordID(id) || !discordFalse(profile["bot"]) || !discordFalse(profile["system"]) || !discordName(name) {
		return "", "", errDiscordUnavailable
	}
	return id, name, nil
}

func discordFalse(v any) bool { return v == nil || v == false }

func discordName(name string) bool {
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 || strings.TrimSpace(name) == "" {
		return false
	}
	for _, r := range name {
		// JSON decoding turns lone surrogates into RuneError.
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func (p *discordLogin) request(ctx context.Context, path string, form url.Values, bearer string) (map[string]any, error) {
	method, body := http.MethodGet, io.Reader(nil)
	if form != nil {
		method, body = http.MethodPost, strings.NewReader(form.Encode())
	}
	r, err := http.NewRequestWithContext(ctx, method, discordIssuer+"/api/v10/"+path, body)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "DiscordBot ("+p.origin+", 0.1) GameHarbor")
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Accept-Encoding", "identity")
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := p.client.Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errDiscordUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, discordMaxReply+1))
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if len(raw) > discordMaxReply || !utf8.Valid(raw) || json.Unmarshal(raw, &result) != nil || result == nil {
		return nil, errDiscordUnavailable
	}
	return result, nil
}

func (p *discordLogin) serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", discordCSP)
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), usb=()")

	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || peer.Addr() != netip.AddrFrom4([4]byte{127, 0, 0, 1}) ||
		r.Host != strings.TrimPrefix(p.origin, "https://") || !discordHeader(r, "X-Forwarded-Proto", "https") {
		discordError(w, http.StatusForbidden, "Access denied.")
		return
	}
	nonce := discordCookie(r, "__Host-gh_discord")
	switch r.Method + " " + r.URL.EscapedPath() {
	case "GET /", "GET /friends":
		discordHTML(w, http.StatusOK, discordPage)
	case "GET " + discordCallback:
		if p.callback(r.URL.RawQuery, nonce) != nil {
			discordHTML(w, http.StatusBadRequest, discordFailed)
			return
		}
		// Drop the query before showing the confirmation screen.
		h.Set("Location", "/friends")
		w.WriteHeader(http.StatusSeeOther)
	case "GET /api/people":
		p.people(w, r, nonce, nil)
	case "POST /api/people":
		kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if !discordHeader(r, "Origin", p.origin) || err != nil || kind != "application/json" || len(r.TransferEncoding) != 0 {
			discordError(w, http.StatusForbidden, "Access denied.")
			return
		}
		if r.ContentLength < 1 || r.ContentLength > discordMaxBody {
			discordError(w, http.StatusBadRequest, "Invalid request size.")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, discordMaxBody))
		if err != nil || len(body) == 0 {
			discordError(w, http.StatusBadRequest, "Invalid request.")
			return
		}
		p.people(w, r, nonce, body)
	default:
		discordError(w, http.StatusNotFound, "Page not found.")
	}
}

// people calls the account side, which takes a.gate. p.mu must not be held here.
func (p *discordLogin) people(w http.ResponseWriter, r *http.Request, nonce string, body []byte) {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		discordError(w, http.StatusBadRequest, "Home sharing is paused.")
		return
	}
	reply, err := p.portal(discordCookie(r, "__Host-gh_profile"), nonce, body)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, errAccountDenied) {
			code = http.StatusForbidden
		}
		discordError(w, code, err.Error())
		return
	}
	discordSetCookie(w, "__Host-gh_profile", reply.Session, 900, http.SameSiteStrictMode)
	discordSetCookie(w, "__Host-gh_discord", reply.Nonce, 300, http.SameSiteLaxMode)
	discordJSON(w, http.StatusOK, reply.Data)
}

func discordHeader(r *http.Request, name, want string) bool {
	values := r.Header.Values(name)
	return len(values) == 1 && values[0] == want
}

// An ambiguous cookie counts as missing.
func discordCookie(r *http.Request, name string) string {
	if found := r.CookiesNamed(name); len(found) == 1 {
		return found[0].Value
	}
	return ""
}

func discordSetCookie(w http.ResponseWriter, name string, value *string, age int, same http.SameSite) {
	if value == nil {
		return
	}
	if *value == "" {
		age = -1 // net/http writes this as Max-Age=0.
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: *value, Path: "/", MaxAge: age, Secure: true, HttpOnly: true, SameSite: same})
}

func discordHTML(w http.ResponseWriter, code int, page string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	io.WriteString(w, page)
}

func discordError(w http.ResponseWriter, code int, message string) {
	discordJSON(w, code, map[string]any{"error": message})
}

func discordJSON(w http.ResponseWriter, code int, data map[string]any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(data)
}
