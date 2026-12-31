package social

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"gameharbor/windows/internal/customsync"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type credentials struct {
	Cert, Key []byte
	Register  string
	Public    bool
}

func keys(root string) (credentials, error) {
	var k credentials
	file := filepath.Join(root, "service-key.json")
	b, e := os.ReadFile(file)
	if e == nil {
		e = json.Unmarshal(b, &k)
		return k, e
	}
	if !os.IsNotExist(e) {
		return k, e
	}
	priv, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return k, e
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "Game Harbor"}, NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().AddDate(5, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{"community.gameharbor.internal"}}
	der, e := x509.CreateCertificate(rand.Reader, cert, cert, &priv.PublicKey, priv)
	if e != nil {
		return k, e
	}
	raw, e := x509.MarshalECPrivateKey(priv)
	if e != nil {
		return k, e
	}
	k = credentials{pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw}), secret(), false}
	return k, save(file, k)
}

type Service struct {
	gate     *minecraftGate
	Code     string
	hub      *Hub
	listener net.Listener
	also     net.Listener // second public address, or nil
	stats    *publicStats // public service only
	cancel   context.CancelFunc
	done     chan struct{}
	wg       sync.WaitGroup
	lock     *os.File
}

// Detect a vanished peer well within hostGrace, including on otherwise idle
// games. TCP probes leave the unframed game protocol untouched.
var relayKeepAlive = net.KeepAliveConfig{
	Enable: true, Idle: 10 * time.Second, Interval: 5 * time.Second, Count: 3,
}

func Start(root, bind, advertise string) (*Service, error) {
	return startService(root, bind, "", advertise, false)
}

// StartPublic is opt-in and never reuses a private community database.
func StartPublic(root, bind, advertise string) (*Service, error) {
	return startService(root, bind, "", advertise, true)
}

// StartPublicAlso also listens on a second address, for networks that block the
// usual port. Both addresses are one service with one set of limits. The join
// code names only the first.
func StartPublicAlso(root, bind, also, advertise string) (*Service, error) {
	return startService(root, bind, also, advertise, true)
}
func startService(root, bind, also, advertise string, public bool) (*Service, error) {
	return startWithGate(root, bind, also, advertise, public, nil)
}
func startWithGate(root, bind, also, advertise string, public bool, gate *minecraftGate) (*Service, error) {
	if also != "" && !public {
		return nil, denied
	}
	if e := os.MkdirAll(root, 0700); e != nil {
		return nil, e
	}
	lc := net.ListenConfig{KeepAliveConfig: relayKeepAlive}
	raw, e := lc.Listen(context.Background(), "tcp4", bind)
	if e != nil {
		return nil, e
	}
	ok := false
	var second net.Listener
	defer func() {
		if !ok {
			raw.Close()
			if second != nil {
				second.Close()
			}
		}
	}()
	if also != "" {
		if second, e = lc.Listen(context.Background(), "tcp4", also); e != nil {
			second = nil
			return nil, fmt.Errorf("Cannot open the second address: %w", e)
		}
	}
	var k credentials
	var lock *os.File
	var meter *publicMeter
	if public {
		lock, e = lockPublic(root)
		if e != nil {
			return nil, e
		}
		defer func() {
			if !ok {
				lock.Close()
			}
		}()
		k, meter, e = preparePublic(root)
	} else {
		if _, err := os.Lstat(filepath.Join(root, "public-usage.json")); !os.IsNotExist(err) {
			return nil, denied
		}
		k, e = keys(root)
	}
	if e != nil {
		return nil, e
	}
	if k.Public != public {
		return nil, denied
	}
	cert, e := tls.X509KeyPair(k.Cert, k.Key)
	if e != nil {
		return nil, e
	}
	hub, e := openHub(root, k.Register)
	if e != nil {
		return nil, e
	}
	hub.gate = gate
	hub.guestPacksOff = os.Getenv("GAME_HARBOR_GUEST_MODS") == "off"
	if advertise == "" {
		advertise = raw.Addr().String()
	}
	registration := k.Register
	if public {
		registration = publicRegister
		hub.public = true
		if ip, err := netip.ParseAddr(os.Getenv("GAME_HARBOR_UNCAPPED_SOURCE")); err == nil && ip.Is4() && ip.IsGlobalUnicast() && !ip.IsPrivate() {
			hub.uncappedSource = ip.String()
		}
		hub.relay.limit = publicPairs
		hub.relay.stats = openStats(root, time.Now())
		hub.meter = meter
	}
	code := strings.Join([]string{"GH7", advertise, hash(string(cert.Certificate[0])), registration}, "/")
	if _, e = parse(code); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	config := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	s := &Service{gate: gate, Code: code, hub: hub, stats: hub.relay.stats, cancel: cancel, done: make(chan struct{}), lock: lock}
	var listener net.Listener = raw
	if public {
		limits := &publicListener{Listener: raw, ctx: ctx, meter: meter, uncappedSource: hub.uncappedSource, sources: map[string]*trafficWindow{}}
		listener = limits
		if gate != nil {
			gate.Listener = publicDoor{gate.Listener, limits}
		}
		if second != nil {
			s.also = tls.NewListener(publicDoor{second, limits}, config)
		}
	}
	s.listener = tls.NewListener(listener, config)
	ok = true
	go s.serve(ctx)
	return s, nil
}
func (s *Service) rotate(root string) error {
	if s.hub.public {
		return denied
	}
	k, e := keys(root)
	if e != nil {
		return e
	}
	k.Register = secret()
	if e = save(filepath.Join(root, "service-key.json"), k); e != nil {
		return e
	}
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.hub.registration = k.Register
	parts := strings.Split(s.Code, "/")
	parts[3] = k.Register
	s.Code = strings.Join(parts, "/")
	return nil
}
func (s *Service) Close() {
	s.cancel()
	if s.gate != nil {
		s.gate.Close()
	}
	s.listener.Close()
	if s.also != nil {
		s.also.Close()
	}
	<-s.done
	s.wg.Wait()
	s.stats.save()
	if s.lock != nil {
		s.lock.Close()
	}
}
func (s *Service) serve(ctx context.Context) {
	defer close(s.done)
	places := 96
	if s.hub.public {
		places = 64 + publicHeld // publicListener admits 64, held refusals are extra
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.stats.run(ctx, &s.hub.relay)
		}()
	}
	slots := make(chan bool, places)
	// One address must not hold every slot. Players behind one router share
	// theirs, so leave room for several relays.
	sources := sourceLimit{open: map[string]int{}, max: 32}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				s.hub.mu.Lock()
				if s.hub.prune(time.Now().Unix()) {
					// Do not revive abandoned sessions at the next restart.
					_ = save(s.hub.file, s.hub.db)
				}
				s.hub.mu.Unlock()
			}
		}
	}()
	var doors sync.WaitGroup
	defer doors.Wait()
	if s.gate != nil {
		doors.Go(func() { s.acceptMinecraft(ctx) })
		if p := s.gate.ports; p != nil {
			doors.Go(func() { p.page.serve(ctx) })
		}
	}
	if s.also != nil {
		doors.Go(func() { s.accept(ctx, s.also, slots, &sources) })
	}
	s.accept(ctx, s.listener, slots, &sources)
}
func (s *Service) accept(ctx context.Context, from net.Listener, slots chan bool, sources *sourceLimit) {
	for {
		c, e := from.Accept()
		if errors.Is(e, net.ErrClosed) || ctx.Err() != nil {
			if e == nil {
				c.Close()
			}
			return
		}
		if e != nil {
			// Running out of files must not close one address for good.
			time.Sleep(100 * time.Millisecond)
			continue
		}
		ip := c.RemoteAddr().(*net.TCPAddr).IP.String()
		if !sources.enter(ip) {
			c.Close()
			continue
		}
		select {
		case slots <- true:
		default:
			sources.leave(ip)
			c.Close()
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer sources.leave(ip)
			defer func() { <-slots }()
			defer c.Close()
			s.handle(ctx, c)
		}()
	}
}

type sourceLimit struct {
	mu   sync.Mutex
	open map[string]int
	max  int
}

func (l *sourceLimit) enter(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open[ip] >= l.max {
		return false
	}
	l.open[ip]++
	return true
}
func (l *sourceLimit) leave(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open[ip]--; l.open[ip] <= 0 {
		delete(l.open, ip)
	}
}
func frame(c net.Conn, v any) error {
	data, e := json.Marshal(v)
	if e != nil {
		return e
	}
	if e = binary.Write(c, binary.BigEndian, uint32(len(data))); e != nil {
		return e
	}
	_, e = c.Write(data)
	return e
}
func read(c net.Conn, v any, limit uint32) error {
	var n uint32
	if e := binary.Read(c, binary.BigEndian, &n); e != nil {
		return e
	}
	if n > limit {
		return denied
	}
	data := make([]byte, n)
	if _, e := io.ReadFull(c, data); e != nil {
		return e
	}
	return json.Unmarshal(data, v)
}

type packet struct {
	Token   string
	Request Request
}

func (s *Service) handle(ctx context.Context, c net.Conn) {
	setRelayTimeout(c)
	c.SetDeadline(time.Now().Add(8 * time.Second))
	var p packet
	if read(c, &p, 8192) != nil {
		return
	}
	// Preserve the small pre-authentication frame for all connections. Only
	// a valid device may send the bounded custom file list in a second frame.
	if p.Request.Op == "guestPack" {
		frame(c, s.guestPack(p.Request, c.RemoteAddr().(*net.TCPAddr).IP.String()))
		return
	}
	if p.Request.Op == "mcShareCustom" && !s.guestPacks() {
		return
	}
	if p.Request.Op == "inviteCustom" || p.Request.Op == "mcShareCustom" {
		s.hub.mu.Lock()
		d, ok := s.hub.db.Devices[hash(p.Token)]
		s.hub.mu.Unlock()
		if !ok || d.Expires <= time.Now().Unix() || frame(c, true) != nil || read(c, &p.Request.syncManifest, customsync.MaxManifest+2) != nil {
			return
		}
	}
	if p.Request.Op == "mcShare" || p.Request.Op == "mcShareCustom" || p.Request.Op == "guestShare" || p.Request.Op == "guestMap" {
		s.shareMinecraft(ctx, c, p)
		return
	}
	if p.Request.Op == "stream" {
		s.stream(ctx, c, p)
		return
	}
	v, e := s.hub.apply(p.Token, p.Request, c.RemoteAddr().(*net.TCPAddr).IP.String())
	if e != nil {
		var pe *os.PathError
		if errors.As(e, &pe) {
			v.Error = "Unable to save community data."
		} else {
			v.Error = e.Error()
		}
	}
	v.MinecraftSharing = s.gate != nil
	v.GuestSync = s.guestPacks()
	v.GuestPorts = s.gate != nil && s.gate.ports != nil
	v.Mappings = s.gate.mappings()
	frame(c, v)
}

// admitStream takes a relay place for the device that asks, or says why not.
// The place is taken under h.mu, so closing the invite always finds it.
func (h *Hub) admitStream(p packet, c net.Conn) (place *pair, side int, d device, reason string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var err error
	defer func() {
		if errors.Is(err, ErrDuplicate) {
			h.relay.stats.refuse(statDuplicate)
		} else if reason != "" {
			h.relay.stats.refuse(reason)
		}
	}()
	now := time.Now()
	d, ok := h.db.Devices[hash(p.Token)]
	if !ok || d.Expires <= now.Unix() {
		return nil, 0, device{}, linkDenied
	}
	// Nobody else may learn anything about an invite, including that it exists.
	i := h.db.Invites[p.Request.ID]
	if i == nil || !i.Room.Relay || !i.Accepted || i.Until <= now.Unix() || d.ID != i.Source && d.ID != i.Recipient {
		return nil, 0, d, linkDenied
	}
	if !h.reachable(i, now.Unix()) {
		return nil, 0, d, linkOffline
	}
	if h.meter != nil && h.meter.spent(now, i.From, i.To) {
		h.relay.fail(i.ID, linkMonth)
		return nil, 0, d, linkMonth
	}
	peer := i.To
	if d.ID != i.Source {
		side, peer = 1, i.From
	}
	// A guest dials only when someone is joining, except for UDP games in apps
	// up to Preview 15. Those connect as soon as the invite is accepted.
	join := side == 1 && (p.Request.Reasons || !udpGame(i.Room.Game))
	place, err = h.relay.reserve(i.ID, side, c, d.Owner, peer, join)
	if err != nil {
		// This includes a second connection for a side that is already here.
		return nil, side, d, linkBusy
	}
	return place, side, d, ""
}

func (s *Service) stream(ctx context.Context, c net.Conn, p packet) {
	h := s.hub
	var pc *publicConn
	if h.public {
		if t, ok := c.(*tls.Conn); ok {
			pc, _ = t.NetConn().(*publicConn)
		}
		if pc == nil {
			return
		}
	}
	place, side, d, reason := s.admitGameStream(p, c)
	reply := func() error {
		if p.Request.Reasons {
			return frame(c, streamReply{OK: reason == "", Reason: reason})
		}
		return frame(c, reason == "")
	}
	if reason != "" {
		// Newer apps wait by themselves.
		if !p.Request.Reasons && d.Owner != "" && pc != nil && pc.hold() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(publicHold):
			}
			c.SetDeadline(time.Now().Add(8 * time.Second))
		}
		reply()
		return
	}
	if reply() != nil {
		h.relay.release(place, side)
		return
	}
	c.SetDeadline(time.Time{})
	if pc != nil {
		// The TLS socket belongs to this authenticated account for the
		// rest of the connection. Never take ownership from the request.
		pc.setRelayAccount(d.Owner)
	}
	h.relay.serve(ctx, place, side, c)
}

type login struct{ Address, Pin, Token string }

func parse(code string) (login, error) {
	parts := strings.Split(strings.TrimSpace(code), "/")
	if len(parts) != 4 || parts[0] != "GH7" || len(parts[2]) != 64 || (len(parts[3]) < 20 && parts[3] != publicRegister) || len(code) > 512 {
		return login{}, errors.New("Paste the complete Game Harbor code.")
	}
	addr, e := netip.ParseAddrPort(parts[1])
	if e != nil || !addr.Addr().Is4() || !addr.Addr().IsGlobalUnicast() && !addr.Addr().IsLoopback() || addr.Port() < 1024 {
		return login{}, errors.New("Invalid community address.")
	}
	return login{parts[1], parts[2], parts[3]}, nil
}

var (
	errIdentity    = errors.New("Game Harbor couldn’t verify the connection. Try again later.")
	errUnreachable = errors.New("Can’t reach Game Harbor. Check your internet connection and try again.")
)

// dial is the only way to open a connection, for account calls and games alike.
// Only the built-in service has a second route.
func (l login) dial(ctx context.Context) (net.Conn, error) {
	if r := online.Load(); r.serves(l) {
		return r.dial(ctx)
	}
	return dialPinned(ctx, l.Address, l.Pin)
}
func dialPinned(ctx context.Context, address, pin string) (net.Conn, error) {
	// Self-hosted endpoints authenticate against the exact certificate in the private code.
	config := &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 || hash(string(cs.PeerCertificates[0].Raw)) != pin {
			return errIdentity
		}
		roots := x509.NewCertPool()
		roots.AddCert(cs.PeerCertificates[0])
		if _, e := cs.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: roots, DNSName: "community.gameharbor.internal"}); e != nil {
			return errIdentity
		}
		return nil
	}}
	d := tls.Dialer{Config: config, NetDialer: &net.Dialer{Timeout: dialLimit, KeepAliveConfig: relayKeepAlive}}
	conn, err := d.DialContext(ctx, "tcp4", address)
	if err == nil {
		setRelayTimeout(conn)
	}
	return conn, err
}
func (l login) call(q Request) (View, error) { return l.ask(context.Background(), q) }
func (l login) ask(ctx context.Context, q Request) (View, error) {
	c, e := l.dial(ctx)
	if e != nil {
		if errors.Is(e, errIdentity) {
			return View{}, errIdentity
		}
		if online.Load().serves(l) {
			return View{}, errUnreachable
		}
		return View{}, errors.New("Cannot reach this community. Check the host and connection.")
	}
	defer c.Close()
	return l.exchange(ctx, c, q)
}

// exchange sends one request. It is never repeated: the service may have acted
// on it even when no answer arrives.
func (l login) exchange(ctx context.Context, c net.Conn, q Request) (View, error) {
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	c.SetDeadline(time.Now().Add(6 * time.Second))
	var v View
	q.SyncApproval, q.SyncAdditions, q.SyncConfigs, q.Carry = "", nil, nil, nil
	q.PrismPlayer = "" // Never forward a local launcher choice to the community.
	e := frame(c, packet{l.Token, q})
	if e == nil && (q.Op == "inviteCustom" || q.Op == "mcShareCustom") {
		var ready bool
		if read(c, &ready, 16) != nil || !ready {
			if q.Op == "mcShareCustom" {
				return View{}, guestNoSetup
			}
			return View{}, errors.New("This community cannot receive custom packs. Send a manual invitation or update the community.")
		}
		e = frame(c, q.syncManifest)
	}
	if e == nil {
		e = read(c, &v, 16<<20)
	}
	if e != nil {
		if r := online.Load(); r.serves(l) {
			r.forget()
		}
		return View{}, errors.New("Community connection interrupted.")
	}
	if v.Error != "" {
		return View{}, errors.New(v.Error)
	}
	return v, nil
}
