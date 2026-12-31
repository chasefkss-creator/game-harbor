// Linux dashboard companion for Friends & chat. The Python host starts it on
// demand, reports running worlds on stdin, and closes stdin to stop it.
package main

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"gameharbor/windows/internal/social"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The host reports every two seconds. A long backup can delay it, which must
// not end invitations to a world that is still running. A closed pipe ends
// this program at once, so an old report only means the host is busy.
const (
	reportLife = 5 * time.Minute
	inviteLife = 15 * time.Second
)

type world struct {
	social.Room
	SyncCode   string
	Stale      bool
	Protected  bool // dedicated session password is set; the password stays on the host
	Restricted bool
	Verified   bool
	Players    []string
	Online     []string // joined players, or nil when the host cannot tell
	ModsDir    string   // custom server mods; the path stays on the host
}

// markCustom accepts a mods folder only for a world with a supported exact
// loader and no published release pin. It reads no files.
func (w *world) markCustom() {
	w.CustomSync = false
	if filepath.Clean(w.ModsDir) == w.ModsDir {
		w.Room.SetCustomMods(w.ModsDir)
	}
	if !w.CustomSync {
		w.ModsDir = ""
	}
}

type report struct {
	DesktopInvite string
	Receipt       string
	WorkshopPort  uint16
	IP            string
	Rooms         []world
}

var receiptFormat = regexp.MustCompile(`^[0-9a-f]{32}$`)

type companion struct {
	offerID, offerLink string // guarded by reportMu, never part of a normal screen
	offerUntil         time.Time
	reportMu           sync.Mutex
	latest             report
	seen               time.Time

	callMu    sync.Mutex
	client    social.Client
	closed    bool
	watching  bool
	refreshed time.Time
}

// follow returns when the host closes the pipe, exits or sends invalid data.
func (c *companion) follow(source io.Reader) {
	in := json.NewDecoder(source)
	for {
		var next report
		if in.Decode(&next) != nil {
			return
		}
		// A one-shot owner handoff is independent of world liveness.
		if next.DesktopInvite != "" || next.Receipt != "" {
			if link := social.DesktopInvite(next.DesktopInvite); link != "" && receiptFormat.MatchString(next.Receipt) {
				c.reportMu.Lock()
				c.offerID, c.offerLink, c.offerUntil = next.Receipt, link, time.Now().Add(2*time.Minute)
				c.reportMu.Unlock()
			}
			continue
		}
		for n := range next.Rooms {
			w := &next.Rooms[n]
			if w.Game == "Minecraft" {
				w.Session = social.PackSession(w.Session, w.Version, w.SyncCode)
			}
			w.markCustom()
		}
		c.reportMu.Lock()
		c.latest, c.seen = next, time.Now()
		c.reportMu.Unlock()
	}
}

func (c *companion) takeInvite(id string) string {
	c.reportMu.Lock()
	defer c.reportMu.Unlock()
	if id == "" || id != c.offerID {
		return ""
	}
	link := c.offerLink
	c.offerID, c.offerLink = "", ""
	if time.Now().After(c.offerUntil) {
		return ""
	}
	return link
}

func (c *companion) fresh() bool {
	c.reportMu.Lock()
	defer c.reportMu.Unlock()
	return !c.seen.IsZero() && time.Since(c.seen) <= inviteLife
}

func (c *companion) current() report {
	c.reportMu.Lock()
	defer c.reportMu.Unlock()
	if c.seen.IsZero() || time.Since(c.seen) > reportLife {
		return report{}
	}
	return c.latest
}

func (c *companion) gameRunning(r social.Room) bool {
	c.reportMu.Lock()
	defer c.reportMu.Unlock()
	if time.Since(c.seen) > inviteLife || c.latest.IP == "" {
		return false
	}
	for _, w := range c.latest.Rooms {
		if !w.Stale && w.Game == r.Game && w.Session == r.Session && w.Address == r.Address && r.Address != "" && strings.HasPrefix(r.Address, c.latest.IP+":") {
			return w.Game == "Terraria" || w.Protected
		}
	}
	return false
}

// online answers from a recent report only. An old one cannot show who is playing.
func (c *companion) online(r social.Room) ([]string, bool) {
	c.reportMu.Lock()
	defer c.reportMu.Unlock()
	if c.seen.IsZero() || time.Since(c.seen) > inviteLife || c.latest.IP == "" || r.Address == "" {
		return nil, false
	}
	for _, w := range c.latest.Rooms {
		if !w.Stale && w.Game == "Minecraft" && w.Session == r.Session && w.Address == r.Address {
			return w.Online, w.Online != nil
		}
	}
	return nil, false
}

// admits checks the player list Minecraft already uses. It never adds a name.
func (w world) admits(player string) error {
	if !w.Restricted {
		return nil
	}
	if player == "" {
		return errors.New("Ask your friend to add their Minecraft Java name to their profile first.")
	}
	for _, name := range w.Players {
		if strings.EqualFold(name, player) {
			return nil
		}
	}
	return errors.New(player + " is not on this world's approved player list. Add them in Game addresses on the host dashboard, then restart Game Harbor and the world.")
}

func (c *companion) account(q social.Request) (social.Screen, error) {
	if social.GuestPackOp(q.Op) {
		return c.client.DesktopGuest(q)
	}
	if q.Op == "testConnection" || q.Op == "gameStatus" {
		// It changes no account state, so chat and invitations need not wait for it.
		return c.client.Handle(q, nil)
	}
	c.callMu.Lock()
	defer c.callMu.Unlock()
	if c.closed {
		return social.Screen{}, errors.New("Friends & chat is closing.")
	}
	if q.Op == "invite" && !c.fresh() {
		return social.Screen{}, errors.New("Game Harbor is busy with your worlds. Try the invitation again in a moment.")
	}
	now := c.current()
	if now.IP == "" && q.Op == "invite" {
		return social.Screen{}, errors.New("Home sharing is paused. Reconnect to your saved network before sending a new invitation.")
	}
	c.client.IP = now.IP
	var rooms []social.Room
	for _, w := range now.Rooms {
		if q.Op == "invite" && q.Room.Session == w.Session {
			if w.Address == "" {
				return social.Screen{}, errors.New("Waiting for current join details. Try again shortly.")
			}
			if e := w.admits(q.Minecraft); e != nil {
				return social.Screen{}, e
			}
		}
		rooms = append(rooms, w.Room)
	}
	result, err := c.client.Handle(q, rooms)
	result.WorkshopPort = now.WorkshopPort
	// Report running sessions for continuity but never offer a paused
	// destination to the host as an invitation target.
	if now.IP == "" {
		result.Rooms = nil
	}
	if err == nil && result.Code == "" && q.Op != "clearPlayer" && !strings.HasSuffix(q.Op, "Direct") {
		c.refreshed = time.Now()
		c.watching = false
		for _, i := range result.Invites {
			if i.Source != "" {
				c.watching = true
				break
			}
		}
	}
	return result, err
}

// Invitations can be accepted long after the host closes the browser tab.
// Keep only the outgoing bridges current. Background work must not launch
// a pending guest install or make a signed-out user come back online.
func (c *companion) refreshHost(interval time.Duration, stop <-chan struct{}) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			c.callMu.Lock()
			if c.watching && !c.closed && time.Since(c.refreshed) >= interval {
				var rooms []social.Room
				for _, w := range c.current().Rooms {
					rooms = append(rooms, w.Room)
				}
				if active, err := c.client.RefreshHost(rooms); err == nil {
					c.watching = active
					c.refreshed = time.Now()
				}
			}
			c.callMu.Unlock()
		}
	}
}

func (c *companion) close() {
	c.callMu.Lock()
	defer c.callMu.Unlock()
	c.closed = true
	c.client.Close()
}

func single(h http.Header, name, want string) bool {
	values := h.Values(name)
	return len(values) == 1 && values[0] == want
}

func (c *companion) handler(authority, key string) http.Handler {
	origin := "http://" + authority
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		head := w.Header()
		head.Set("Cache-Control", "no-store")
		head.Set("X-Content-Type-Options", "nosniff")
		head.Set("Referrer-Policy", "same-origin")
		head.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if r.Host != authority {
			http.Error(w, "Invalid address", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/":
			if r.Method != http.MethodGet {
				http.Error(w, "Invalid request", http.StatusMethodNotAllowed)
				return
			}
			// The page holds no secret. The key arrives in the URL fragment,
			// which browsers never send to a server.
			nonce := rand.Text()
			head.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-"+nonce+"'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
			head.Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, pageTop+social.Panel+pageEnd+`<script nonce="`+nonce+`">`+script()+boot+`</script></body></html>`)
		case "/account":
			site := r.Header.Get("Sec-Fetch-Site")
			if r.Method != http.MethodPost || !single(r.Header, "Origin", origin) ||
				!single(r.Header, "Content-Type", "application/json") ||
				site != "" && site != "same-origin" ||
				len(r.Header.Values("X-Harbor")) != 1 ||
				subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Harbor")), []byte(key)) != 1 {
				http.Error(w, "Open Friends & chat from your Game Harbor dashboard.", http.StatusForbidden)
				return
			}
			var q social.Request
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&q) != nil {
				http.Error(w, "Invalid request.", http.StatusBadRequest)
				return
			}
			if q.Op == "takeDesktopInvite" {
				head.Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]string{"Invite": c.takeInvite(q.ID)})
				return
			}
			screen, e := c.account(q)
			if e == nil {
				screen, e = screen.FinishProfileCheck()
			}
			if e != nil {
				http.Error(w, e.Error(), http.StatusBadRequest)
				return
			}
			head.Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(screen)
		default:
			http.NotFound(w, r)
		}
	})
}

// startupNetwork answers once and exits. It opens no listener and saves nothing.
func startupNetwork(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("startup-network", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	data := flags.String("data", "", "Private storage directory")
	if flags.Parse(args) != nil || *data == "" || flags.NArg() != 0 {
		return errors.New("Use --startup-network -data DIR.")
	}
	s, err := social.StartupNetwork(*data)
	if err != nil {
		return json.NewEncoder(out).Encode(map[string]string{"error": err.Error()})
	}
	return json.NewEncoder(out).Encode(struct {
		Connection string
		Public     bool
	}{s.Connection, s.Public})
}

func run() error {
	if len(os.Args) == 2 && os.Args[1] == "--pack-hub" {
		return packHub(os.Stdin, os.Stdout)
	}
	if len(os.Args) == 2 && os.Args[1] == "--compare-profile" {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, social.MaxProfileRequest+1))
		if err != nil {
			return errors.New("Could not read this profile request.")
		}
		result, err := social.InspectLocalProfile(data)
		if err != nil {
			return json.NewEncoder(os.Stdout).Encode(map[string]string{"error": err.Error()})
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	if len(os.Args) > 1 && os.Args[1] == "--startup-network" {
		return startupNetwork(os.Args[2:], os.Stdout)
	}
	data := flag.String("data", "", "Private storage directory")
	guard := flag.Int("prism-guard", -1, "Inherited workshop lock channel")
	curse := flag.Int("curse-key", -1, "Inherited CurseForge key channel")
	flag.Parse()
	if *data == "" {
		return errors.New("Open Friends & chat from the Game Harbor dashboard.")
	}
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	if e := os.MkdirAll(*data, 0700); e != nil {
		return e
	}
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer ln.Close()
	c := &companion{client: social.Client{Home: *data}}
	// Take both channels before anything can start a game. The copies that
	// FileConn makes close on exec, so Prism and Java never inherit them.
	if *guard >= 3 {
		conn, err := inherited(*guard)
		if err != nil {
			return errors.New("Could not connect to the workshop.")
		}
		defer conn.Close()
		c.client.Technic = invitePackHub(conn)
	}
	if *curse >= 3 {
		conn, err := inherited(*curse)
		if err != nil {
			return errors.New("Could not connect to Mod sources.")
		}
		defer conn.Close()
		c.client.CurseKey = curseKey(conn)
	}
	// A dedicated world has server.properties in its working directory
	// before Java starts listening, even during a delayed supervisor report.
	c.client.LANManaged = func(pid, _ int) bool {
		_, err := os.Stat(fmt.Sprintf("/proc/%d/cwd/server.properties", pid))
		return !os.IsNotExist(err)
	}
	c.client.LANHost = func() string {
		c.reportMu.Lock()
		defer c.reportMu.Unlock()
		if time.Since(c.seen) > inviteLife {
			return ""
		}
		return c.latest.IP
	}
	c.client.GameRunning = c.gameRunning
	c.client.MinecraftRunning = func(r social.Room, anyone bool) bool {
		c.reportMu.Lock()
		defer c.reportMu.Unlock()
		if time.Since(c.seen) > inviteLife || c.latest.IP == "" {
			return false
		}
		for _, w := range c.latest.Rooms {
			if w.Game == "Minecraft" && w.Session == r.Session && w.Address == r.Address && w.Restricted != anyone && (anyone || len(w.Players) > 0) && w.Verified {
				return true
			}
		}
		return false
	}
	c.client.MinecraftPlayers = c.online
	authority := ln.Addr().String()
	key := rand.Text()
	srv := &http.Server{
		Handler:           c.handler(authority, key),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	ended := make(chan struct{})
	go func() { c.follow(os.Stdin); close(ended) }()
	stopRefresh := make(chan struct{})
	defer close(stopRefresh)
	go c.refreshHost(4*time.Second, stopRefresh)
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	// Only the parent process reads this pipe.
	if e = json.NewEncoder(os.Stdout).Encode(map[string]string{"url": "http://" + authority + "/#" + key}); e == nil {
		select {
		case <-ended:
		case <-quit:
		case e = <-failed:
		}
	}
	// A slow remote call must not keep an orphan running.
	time.AfterFunc(8*time.Second, func() { os.Exit(1) })
	srv.Close()
	c.close()
	return e
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("Friends & chat: ")
	if e := run(); e != nil {
		log.Fatal(e)
	}
}

// Windows approves a name when inviting. Linux requires an existing approval,
// so the shared confirmation must not promise to add one.
//
//go:embed art.js
var art string

func script() string {
	return art + "\n;" + strings.Replace(social.Script,
		"On a restricted world check access for '+(friend.Minecraft||'their Java name')+'. Windows adds this player to the approved list. Verify the name before continuing.",
		"If this world has an approved player list, '+(friend.Minecraft||'their Java name')+' must already be on it.", 1)
}

const pageTop = `<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Game Harbor</title>
<style>
:root{color-scheme:dark;font:16px/1.5 Inter,system-ui,sans-serif;color:#f8f7ff;background:#0d1020}
*{box-sizing:border-box}[hidden]{display:none!important}
body{margin:0;min-height:100vh;padding-bottom:3rem;background:radial-gradient(ellipse 78% 60% at 50% 4%,#211f40,transparent)}
header,main{width:min(900px,92%);margin-inline:auto}
header{display:flex;align-items:center;min-height:84px;gap:.65rem;font-size:1.29rem;font-weight:700;letter-spacing:-.04em}
main{border:1px solid #414569;border-radius:22px;background:#161a30;overflow:hidden;box-shadow:0 22px 70px #06071965}
.hero{position:relative;isolation:isolate;min-height:168px;padding:30px 34px;background:#222449;overflow:hidden}
.hero svg{position:absolute;right:0;bottom:0;height:100%;z-index:-1;mask-image:linear-gradient(90deg,transparent,black 40%)}
.hero h1{margin:0;font-size:clamp(1.8rem,4vw,2.2rem);letter-spacing:-.043em}
.hero p{max-width:48%;margin:8px 0 0;color:#e3e2fb}
.content{padding:20px 28px}
#worlds{margin:0 6px 14px;padding:12px 15px;border-radius:12px;background:#18303c;color:#86e3c6;overflow-wrap:anywhere}
.hint{margin:0 6px;color:#c0c6e0;font-size:.9rem}
:focus-visible{outline:3px solid #9ae4ff;outline-offset:3px}
@media(max-width:660px){.hero{padding:20px 16px 90px}.hero p{max-width:none}.content{padding:16px 10px}}
</style></head><body>
<header><svg width="35" height="35" viewBox="0 0 36 36" aria-hidden="true"><path fill="#b694ff" d="M1 24 19 1v23zM1 27h34l-5 6H7z"/><path fill="#865aff" d="M21 8v16h14zM19 1 11 24h8z"/></svg>Game Harbor</header>
<main><div class="hero">
<svg viewBox="0 0 420 168" aria-hidden="true">
<defs><linearGradient id="artSky" x2="0" y2="1"><stop stop-color="#222449"/><stop offset=".5" stop-color="#51538e"/><stop offset="1" stop-color="#ffbf92"/></linearGradient>
<linearGradient id="artBeam"><stop stop-color="#fff1c9" stop-opacity="0"/><stop offset="1" stop-color="#fff1c9" stop-opacity=".6"/></linearGradient></defs>
<path fill="url(#artSky)" d="M0 0h420v126H0z"/>
<g fill="#fff7de"><circle cx="150" cy="24" r="1.3"/><circle cx="214" cy="44" r="1"/><circle cx="262" cy="18" r="1.3"/><circle cx="386" cy="30" r="1.2"/></g>
<path fill="#494779" d="M0 112 90 80l70 26 60-18 70 24 130-30v50H0z"/>
<path fill="#2b3156" d="M0 122h420v46H0z"/>
<path fill="url(#artBeam)" d="M326 44 100 22v66l226-38z"/>
<path fill="#1c2241" d="M232 168l34-28 40-14 50-8 64 4v46z"/>
<path fill="#ffe4cb" d="M318 54h20l9 70h-38z"/>
<path fill="#ef7976" d="m315 80 25-12 2 14-29 13zm-4 27 33-14 2 14-37 15z"/>
<path fill="#29253f" d="M313 51h30v6h-30zM317 38h22v13h-22zM314 38l14-11 14 11z"/>
<path fill="#ffecb3" d="M318 39h9v11h-9zm11 0h9v11h-9z"/>
</svg>
<h1>Friends &amp; chat</h1><p>Message friends and invite them to your running worlds.</p></div>
<div class="content"><div id="startupNetwork" hidden></div><p id="worlds" role="status">Checking for running worlds…</p>
<button hidden id="people"></button>
`

const pageEnd = `<p class="hint">Closing this tab leaves you online. Use Stop Friends &amp; chat on the host dashboard, or close Game Harbor, to disconnect.</p></div></main>
`

const boot = `
(()=>{
 const join=location.hash.startsWith("#join-"),account=location.hash.startsWith("#account-"),offered=location.hash.slice(join?6:account?9:1),worlds=document.getElementById('worlds');
 const receipt=join && /^([A-Z2-7]{26,64})\.([a-f0-9]{32})$/.exec(offered);
 if(offered){sessionStorage.setItem('harbor',receipt?receipt[1]:offered);history.replaceState(null,'','/')}
 const key=sessionStorage.getItem('harbor');
 if(!key){
  document.getElementById('social').hidden=true;
  worlds.textContent='Open Friends & chat from your Game Harbor dashboard.';
  return;
 }
 const rpc=async q=>{
  let r;
  try{r=await fetch('/account',{method:'POST',headers:{'Content-Type':'application/json','X-Harbor':key},body:JSON.stringify(q)})}
  catch{worlds.textContent='Friends & chat is closed.';throw 'Reopen Friends & chat from your Game Harbor dashboard.'}
  if(!r.ok)throw (await r.text()).trim();
  const s=await r.json(),rooms=s.Rooms||[];
  if(!join&&!account&&q.Op!=="clearPlayer"&&!q.Op.endsWith('Direct')&&!q.Op.endsWith('GuestPack')&&!['forget','compareInvite','testConnection','gameStatus'].includes(q.Op))worlds.textContent=rooms.length?'Running now: '+rooms.map(w=>[w.Game,w.Version,w.Pack,w.Address].filter(Boolean).join(' · ')).join(' | '):'No world is running. Start one on the Game Harbor dashboard to invite friends.';
  return s;
 };
 const panel=startCommunity(rpc);
 if(join||account){
   worlds.textContent="";
   document.querySelector('.hero').hidden=true;
   document.querySelector('main').style.width='min(1150px,95%)';
   panel.navigate(account?'profile':'join');
   if(receipt)rpc({Op:'takeDesktopInvite',ID:receipt[2]}).then(({Invite})=>{
     if(!Invite)throw Error();
     panel.offerInvite(Invite);
   }).catch(()=>{worlds.textContent='Reopen the link or choose Paste invite link to review it.'});
 }
})();
`
