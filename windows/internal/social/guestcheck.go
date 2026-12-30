package social

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// GuestCheck says what happened when this app tried its own guest address the
// way a friend would. The page owns the wording.
type GuestCheck struct {
	State  string
	Reason string `json:",omitempty"`
	At     int64  `json:",omitempty"` // when it finished
}

const (
	checkRunning    = "checking"
	checkOK         = "ok"         // the game replied through the relay
	checkReachable  = "reachable"  // the path works but the game cannot confirm it
	checkFailed     = "failed"     // see Reason
	checkUnverified = "unverified" // nothing failed and nothing was proved

	whyDNS     = "dns"     // the name does not lead to the relay
	whyBlocked = "blocked" // the relay's port cannot be reached
	whyRelay   = "relay"   // the relay took the connection, then lost it
	whyServer  = "server"  // the game is not answering on this PC either
	whyWorld   = "world"   // another server answered
	whyFull    = "full"    // guests hold every connection. Only with unverified.
)

// The relay gets most of the time. What is left asks the local game why.
const (
	checkTotal = 10 * time.Second
	checkRelay = 7 * time.Second
	checkDNS   = 3 * time.Second
	checkLocal = 2500 * time.Millisecond
	checkGreet = 1500 * time.Millisecond
	checkReply = 700 * time.Millisecond
	maxStatus  = 1 << 20
)

func failedCheck(why string) GuestCheck { return GuestCheck{State: checkFailed, Reason: why} }

// guestTarget comes from the live share, never from the page.
type guestTarget struct {
	share   *mcShare
	relay   string // the community's own address
	ports   []guestPort
	resolve func(context.Context, string) ([]netip.Addr, error)
}

// guestPort pairs an advertised address with the verified local one.
type guestPort struct{ network, address, local string }

// guestTester checks one game. Games without an entry get genericTest.
type guestTester interface {
	test(context.Context, *guestTarget) GuestCheck
}

var guestTests = map[string]guestTester{
	"Minecraft":       javaTest{},
	"Terraria":        terrariaTest{},
	"Project Zomboid": datagramTest{answers: true},
	"Palworld":        datagramTest{},
}

// guestChecks belongs to a Client and is guarded by its mu.
type guestChecks struct {
	last    *guestCheck
	off     bool // tests of the raw path need every slot and no approval
	resolve func(context.Context, string) ([]netip.Addr, error)
}
type guestCheck struct {
	share  *mcShare
	done   chan struct{}
	mu     sync.Mutex
	result GuestCheck
}

// checkGuest starts a test for a new address or on request, and reports the
// latest one for the current address. It never waits for the network.
func (c *Client) checkGuest(l login, op string, s *Screen) {
	m := c.sharing
	if m == nil || m.ctx.Err() != nil || c.checks.off {
		return
	}
	k := c.checks.last
	if k == nil || k.share != m || op == "testGuest" && k.finished() {
		var before chan struct{}
		if k != nil {
			before = k.done
		}
		k = &guestCheck{share: m, done: make(chan struct{}), result: GuestCheck{State: checkRunning}}
		c.checks.last = k
		go k.run(newGuestTarget(m, l.Address, c.checks.resolve), before)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	v := k.result
	s.GuestCheck = &v
}

func (k *guestCheck) finished() bool {
	select {
	case <-k.done:
		return true
	default:
		return false
	}
}

func (k *guestCheck) run(t *guestTarget, before chan struct{}) {
	defer close(k.done)
	if before != nil {
		<-before // it ends at once: its share is gone or it had finished
	}
	ctx, cancel := context.WithTimeout(t.share.ctx, checkTotal)
	defer cancel()
	v := t.run(ctx)
	if t.share.ctx.Err() != nil {
		return // stopped. Nobody may see a result for a dead address.
	}
	v.At = time.Now().Unix()
	k.mu.Lock()
	k.result = v
	k.mu.Unlock()
}

func newGuestTarget(m *mcShare, relay string, resolve func(context.Context, string) ([]netip.Addr, error)) *guestTarget {
	if m.custom != nil {
		t := &guestTarget{share: m, relay: relay, resolve: resolve}
		for n, p := range m.custom.Ports {
			t.ports = append(t.ports, guestPort{p.Proto, net.JoinHostPort(m.custom.IP, strconv.Itoa(p.Public)), m.custom.pin.targets[n].String()})
		}
		return t
	}
	network, address := "tcp", m.address
	if udpGame(m.room.Game) {
		network = "udp"
	}
	if !strings.Contains(address, ":") {
		address = net.JoinHostPort(address, "25565")
	}
	if resolve == nil {
		resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
		}
	}
	return &guestTarget{share: m, relay: relay, resolve: resolve, ports: []guestPort{{network, address, m.room.Address}}}
}

func (t *guestTarget) run(ctx context.Context) GuestCheck {
	// A test needs a connection of its own. Leave the last ones to players.
	if int(t.share.open.Load()) >= t.share.places() {
		return GuestCheck{State: checkUnverified, Reason: whyFull}
	}
	tester := guestTests[t.share.room.Game]
	if t.share.custom != nil {
		tester = customTest{}
	} else if tester == nil {
		tester = genericTest{}
	}
	v := tester.test(ctx, t)
	if v.State == checkFailed && (v.Reason == whyRelay || v.Reason == whyBlocked) && int(t.share.open.Load()) >= t.share.places() {
		return GuestCheck{State: checkUnverified, Reason: whyFull}
	}
	return v
}

// locate resolves an advertised address as a guest would. A relay on the
// internet cannot point this PC at something on the host's own network.
func (t *guestTarget) locate(ctx context.Context, address string) (netip.AddrPort, bool) {
	if ap, e := netip.ParseAddrPort(address); e == nil {
		return ap, ap.Addr().Is4()
	}
	host, port, e := net.SplitHostPort(address)
	if e != nil {
		return netip.AddrPort{}, false
	}
	n, e := net.LookupPort("tcp", port)
	if e != nil {
		return netip.AddrPort{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, checkDNS)
	defer cancel()
	found, e := t.resolve(ctx, host)
	if e != nil || len(found) == 0 {
		return netip.AddrPort{}, false
	}
	ap := netip.AddrPortFrom(found[0].Unmap(), uint16(n))
	return ap, ap.Addr().Is4() && (homeCode(t.relay) || !homeCode(ap.String()))
}

// dial connects to the relay's public port, or gives the reason it could not.
func (t *guestTarget) dial(ctx context.Context, address string) (net.Conn, string) {
	ap, ok := t.locate(ctx, address)
	if !ok {
		return nil, whyDNS
	}
	c, e := dialCheck(ctx, "tcp4", ap.String())
	if e == nil {
		return c, ""
	}
	if relay, e := netip.ParseAddrPort(t.relay); e == nil && relay.Addr() != ap.Addr() {
		return nil, whyDNS
	}
	return nil, whyBlocked
}

// checkConn closes with its context, so stopping never waits for a read.
type checkConn struct {
	net.Conn
	stop func() bool
}

func (c checkConn) Close() error { c.stop(); return c.Conn.Close() }
func dialCheck(ctx context.Context, network, address string) (net.Conn, error) {
	var d net.Dialer
	c, e := d.DialContext(ctx, network, address)
	if e != nil {
		return nil, e
	}
	if until, ok := ctx.Deadline(); ok {
		c.SetDeadline(until)
	}
	return checkConn{c, context.AfterFunc(ctx, func() { c.Close() })}, nil
}

// readSoon limits one read without outliving the check.
func readSoon(ctx context.Context, c net.Conn, wait time.Duration, b []byte) (int, error) {
	until, _ := ctx.Deadline()
	if soon := time.Now().Add(wait); until.IsZero() || soon.Before(until) {
		c.SetReadDeadline(soon)
		defer c.SetReadDeadline(until)
	}
	return c.Read(b)
}
func timedOut(e error) bool {
	var n net.Error
	return errors.As(e, &n) && n.Timeout()
}

type javaTest struct{}

// javaStatus keeps only what stays the same while players come and go.
type javaStatus struct{ version, description, max string }

func (javaTest) test(ctx context.Context, t *guestTarget) GuestCheck {
	p := t.ports[0]
	early, cancel := context.WithTimeout(ctx, checkRelay)
	defer cancel()
	c, why := t.dial(early, p.address)
	if why != "" {
		return failedCheck(why)
	}
	got, e := askJava(c, p.address)
	c.Close()
	if e != nil {
		_, up, e := localJava(ctx, p)
		switch {
		case up && e == nil:
			return failedCheck(whyRelay)
		case up && !timedOut(e):
			// A server that hides its status hangs up the same way either side.
			return GuestCheck{State: checkUnverified}
		}
		return failedCheck(whyServer)
	}
	// Some servers pick a new greeting for every ping. Ask a few times before
	// calling it another world, and ignore a greeting that will not hold still.
	var first javaStatus
	moving := false
	for n := range 4 {
		own, up, e := localJava(ctx, p)
		if !up {
			return failedCheck(whyServer)
		}
		if e != nil || own == got {
			return GuestCheck{State: checkOK}
		}
		if n == 0 {
			first = own
		}
		moving = moving || own.description != first.description
		if !pause(ctx, 100*time.Millisecond) {
			break
		}
	}
	if moving && first.version == got.version && first.max == got.max {
		return GuestCheck{State: checkOK}
	}
	return failedCheck(whyWorld)
}

// localJava also says whether anything is listening. It sends the public name,
// because a proxy may pick a world by it.
func localJava(ctx context.Context, p guestPort) (javaStatus, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, checkLocal)
	defer cancel()
	c, e := dialCheck(ctx, "tcp4", p.local)
	if e != nil {
		return javaStatus{}, false, e
	}
	defer c.Close()
	v, e := askJava(c, p.address)
	if e != nil && ctx.Err() != nil {
		e = ctx.Err() // closing on time is still a timeout
	}
	return v, true, e
}

func askJava(c net.Conn, address string) (javaStatus, error) {
	return askJavaCount(c, address, nil)
}

func askJavaCount(c net.Conn, address string, count *string) (v javaStatus, _ error) {
	host, port, e := net.SplitHostPort(address)
	if e != nil {
		return v, e
	}
	n, e := net.LookupPort("tcp", port)
	if e != nil {
		return v, e
	}
	// Protocol -1 asks for a status without claiming a version.
	hello := binary.AppendUvarint([]byte{0}, 0xffffffff)
	hello = binary.AppendUvarint(hello, uint64(len(host)))
	hello = append(hello, host...)
	hello = append(binary.BigEndian.AppendUint16(hello, uint16(n)), 1)
	hello = append(binary.AppendUvarint(nil, uint64(len(hello))), hello...)
	if _, e = c.Write(append(hello, 1, 0)); e != nil {
		return v, e
	}
	in := bufio.NewReader(io.LimitReader(c, maxStatus+16))
	size, e := binary.ReadUvarint(in)
	if e != nil {
		return v, e
	}
	id, e := binary.ReadUvarint(in)
	if e != nil {
		return v, e
	}
	length, e := binary.ReadUvarint(in)
	if e != nil {
		return v, e
	}
	if id != 0 || size > maxStatus || length > size {
		return v, denied
	}
	data := make([]byte, length)
	if _, e = io.ReadFull(in, data); e != nil {
		return v, e
	}
	var all map[string]json.RawMessage
	if e = json.Unmarshal(data, &all); e != nil {
		return v, e
	}
	if all == nil {
		return v, denied
	}
	var players struct{ Max, Online json.RawMessage }
	json.Unmarshal(all["players"], &players)
	if count != nil {
		var max, online *int
		if json.Unmarshal(players.Max, &max) == nil && json.Unmarshal(players.Online, &online) == nil && max != nil && online != nil && *max > 0 && *max <= 1000000 && *online >= 0 && *online <= 1000000 {
			*count = fmt.Sprintf("%d / %d players", *online, *max)
		}
	}
	return javaStatus{string(all["version"]), string(all["description"]), string(players.Max)}, nil
}

type terrariaTest struct{}

func (terrariaTest) test(ctx context.Context, t *guestTarget) GuestCheck {
	p := t.ports[0]
	early, cancel := context.WithTimeout(ctx, checkRelay)
	defer cancel()
	c, why := t.dial(early, p.address)
	if why != "" {
		return failedCheck(why)
	}
	known, e := askTerraria(early, c)
	c.Close()
	if e == nil {
		if known {
			return GuestCheck{State: checkOK}
		}
		return GuestCheck{State: checkReachable}
	}
	late, stop := context.WithTimeout(ctx, checkLocal)
	defer stop()
	if c, e = dialCheck(late, "tcp4", p.local); e != nil {
		return failedCheck(whyServer)
	}
	defer c.Close()
	if _, e = askTerraria(late, c); e != nil {
		return failedCheck(whyServer)
	}
	return failedCheck(whyRelay)
}

// askTerraria offers a version no server has. The game answers by turning it
// away, so the test never takes a player slot or needs the password.
func askTerraria(ctx context.Context, c net.Conn) (known bool, _ error) {
	var head [3]byte
	n, e := readSoon(ctx, c, checkGreet, head[:])
	if n > 0 {
		return true, nil
	}
	if !timedOut(e) || ctx.Err() != nil {
		return false, e
	}
	const version = "Terraria0"
	hello := append([]byte{byte(4 + len(version)), 0, 1, byte(len(version))}, version...)
	if _, e = c.Write(hello); e != nil {
		return false, e
	}
	if _, e = io.ReadFull(c, head[:]); e != nil {
		return false, e
	}
	// Turned away, let in or asked for a password.
	return binary.LittleEndian.Uint16(head[:]) >= 3 && (head[2] == 2 || head[2] == 3 || head[2] == 37), nil
}

// datagramTest approves this network as a guest does, then sends Steam's public
// server query. answers is false for a game that ignores it on its game port.
type datagramTest struct{ answers bool }

func (d datagramTest) test(ctx context.Context, t *guestTarget) GuestCheck {
	p := t.ports[0]
	early, cancel := context.WithTimeout(ctx, checkRelay)
	defer cancel()
	if why := t.approve(early, p.address, "/join"); why == whyFull {
		return GuestCheck{State: checkUnverified, Reason: why}
	} else if why != "" {
		return failedCheck(why)
	}
	// The host app sees the query pass, even if the game says nothing. Close
	// that stream afterwards or it would hold a player's place for 90 seconds.
	w := &t.share.probes
	w.begin()
	defer w.end()
	c, e := dialCheck(early, "udp4", p.address)
	if e != nil {
		return failedCheck(whyBlocked)
	}
	stop := func() bool { return !d.answers && w.arrived() }
	got, e := querySteam(early, c, 5, stop)
	c.Close()
	arrived := w.arrived()
	if e == nil && !d.answers {
		return GuestCheck{State: checkReachable}
	}
	own, local := localSteamInfo(ctx, p.local, d.answers)
	switch {
	case e == nil && local == nil && own != got:
		return failedCheck(whyWorld)
	case e == nil:
		return GuestCheck{State: checkOK}
	case errors.Is(local, errNoServer):
		return failedCheck(whyServer)
	case !arrived:
		return failedCheck(whyBlocked)
	case local == nil && d.answers:
		return failedCheck(whyRelay)
	}
	return GuestCheck{State: checkReachable}
}

// approve uses the same page as a guest. It allows this PC's internet address
// until sharing stops, as it would for a guest on this network.
func (t *guestTarget) approve(ctx context.Context, address, path string) string {
	var connected atomic.Bool // a cancelled dial can finish after Do returns
	client := http.Client{
		Transport: &http.Transport{
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: 8192,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				c, e := dialCheck(ctx, "tcp4", address)
				connected.Store(e == nil)
				return c, e
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	for _, method := range []string{"GET", "POST"} {
		r, e := http.NewRequestWithContext(ctx, method, "http://"+address+path, nil)
		if e != nil {
			return whyRelay
		}
		if method == "POST" {
			r.Header.Set("Origin", "http://"+address)
		}
		connected.Store(false)
		res, e := client.Do(r)
		if e != nil {
			if connected.Load() {
				return whyRelay
			}
			return whyBlocked
		}
		body, _ := io.ReadAll(io.LimitReader(res.Body, 8192))
		res.Body.Close()
		if res.StatusCode == http.StatusServiceUnavailable {
			return whyFull
		}
		// Something else on the way may answer web requests.
		if res.StatusCode != 200 || !bytes.Contains(body, []byte("Game Harbor")) {
			return whyRelay
		}
	}
	return ""
}

const steamInfo = "\xff\xff\xff\xffTSource Engine Query\x00"

func isSteamInfo(b []byte) bool {
	return (len(b) == len(steamInfo) || len(b) == len(steamInfo)+4) && string(b[:len(steamInfo)]) == steamInfo
}

var errNoServer = errors.New("nothing is listening")

// querySteam returns the parts of the answer that name the server. enough ends
// it early, once another query would tell us nothing.
func querySteam(ctx context.Context, c net.Conn, tries int, enough func() bool) (string, error) {
	query := []byte(steamInfo)
	buf := make([]byte, 2048)
	challenged := 0
	for ; tries > 0; tries-- {
		if _, e := c.Write(query); e != nil {
			return "", errNoServer
		}
		until := time.Now().Add(checkReply)
	reading:
		for ctx.Err() == nil {
			n, e := readSoon(ctx, c, time.Until(until), buf)
			switch {
			case timedOut(e):
				break reading
			case e != nil && ctx.Err() == nil:
				return "", errNoServer // the port is closed
			case e != nil:
				return "", e
			}
			b := buf[:n]
			if n < 6 || string(b[:4]) != steamInfo[:4] {
				continue
			}
			if b[4] == 'A' && n >= 9 && challenged < 3 {
				query = append([]byte(steamInfo), b[5:9]...)
				challenged++
				tries++
				break reading
			}
			if b[4] == 'I' {
				// Name, map, folder and game. Player counts change.
				if parts := bytes.SplitN(b[6:], []byte{0}, 5); len(parts) == 5 {
					return string(bytes.Join(parts[:4], []byte{0})), nil
				}
			}
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if enough() {
			break
		}
	}
	return "", context.DeadlineExceeded
}

func localSteamInfo(ctx context.Context, address string, answers bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, checkLocal)
	defer cancel()
	to, e := net.ResolveUDPAddr("udp4", address)
	if e != nil {
		return "", e
	}
	c, e := net.DialUDP("udp4", nil, to)
	if e != nil {
		return "", e
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	if e = reportGamePortClosed(c); e != nil {
		return "", e
	}
	tries := 1
	if answers {
		tries = 3
	}
	return querySteam(ctx, c, tries, func() bool { return false })
}

// probeStreams spots the test's own query as it reaches this app.
type probeStreams struct {
	mu   sync.Mutex
	on   bool
	seen bool
	open map[*bridge]context.CancelFunc
}

func (w *probeStreams) begin() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.on, w.seen, w.open = true, false, map[*bridge]context.CancelFunc{}
}

// end closes streams that carried only server queries during the test. If one
// was a guest browsing, their next packet opens another.
func (w *probeStreams) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.on = false
	for _, cancel := range w.open {
		cancel()
	}
	w.open = nil
}
func (w *probeStreams) arrived() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.seen
}

// watch must run before the stream opens. Call the result once it has ended.
func (w *probeStreams) watch(b *bridge, cancel context.CancelFunc) func() {
	playing := false // only the reading goroutine uses it
	forget := func() { w.mu.Lock(); delete(w.open, b); w.mu.Unlock() }
	b.seen = func(p []byte) {
		if playing {
			return
		}
		if !isSteamInfo(p) {
			playing = true
			forget()
			return
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.on {
			w.seen = true
			w.open[b] = cancel
		}
	}
	return forget
}

// genericTest knows nothing about the game, so it sends nothing to it.
type genericTest struct{}

func (genericTest) test(ctx context.Context, t *guestTarget) GuestCheck {
	early, cancel := context.WithTimeout(ctx, checkRelay)
	defer cancel()
	state := checkReachable
	for _, p := range t.ports {
		if p.network != "tcp" {
			state = checkUnverified
			continue
		}
		c, why := t.dial(early, p.address)
		if why != "" {
			return failedCheck(why)
		}
		_, e := readSoon(early, c, checkReply, make([]byte, 1))
		c.Close()
		if e == nil || timedOut(e) {
			continue
		}
		// Dropped at once. A closed game port looks the same from outside.
		late, stop := context.WithTimeout(ctx, checkLocal)
		own, e := dialCheck(late, "tcp", p.local)
		if e == nil {
			own.Close()
		}
		stop()
		if e != nil {
			return failedCheck(whyServer)
		}
		return failedCheck(whyRelay)
	}
	return GuestCheck{State: state}
}

// customTest confirms the network first when the share asks guests to, because
// its TCP ports stay closed until then. It sends the unknown game nothing.
type customTest struct{}

func (customTest) test(ctx context.Context, t *guestTarget) GuestCheck {
	if page := t.share.custom.Page; page != "" {
		early, cancel := context.WithTimeout(ctx, checkRelay)
		defer cancel()
		address, path, _ := strings.Cut(strings.TrimPrefix(page, "http://"), "/")
		switch why := t.approve(early, address, "/"+path); why {
		case "":
		case whyFull:
			return GuestCheck{State: checkUnverified, Reason: whyFull}
		default:
			return failedCheck(why)
		}
	}
	return genericTest{}.test(ctx, t)
}

// places is how many connections guests can hold at once.
func (m *mcShare) places() int {
	if m.custom != nil {
		return guestBudget(m.custom.maps)
	}
	return mcConnections
}
