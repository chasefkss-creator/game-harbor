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
	Code     string
	hub      *Hub
	listener net.Listener
	cancel   context.CancelFunc
	done     chan struct{}
	wg       sync.WaitGroup
	lock     *os.File
}

func Start(root, bind, advertise string) (*Service, error) {
	return startService(root, bind, advertise, false)
}

// StartPublic is opt-in and never reuses a private community database.
func StartPublic(root, bind, advertise string) (*Service, error) {
	return startService(root, bind, advertise, true)
}
func startService(root, bind, advertise string, public bool) (*Service, error) {
	if e := os.MkdirAll(root, 0700); e != nil {
		return nil, e
	}
	raw, e := net.Listen("tcp4", bind)
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			raw.Close()
		}
	}()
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
	if advertise == "" {
		advertise = raw.Addr().String()
	}
	registration := k.Register
	if public {
		registration = publicRegister
		hub.public = true
		hub.relay.limit = publicPairs
	}
	code := strings.Join([]string{"GH7", advertise, hash(string(cert.Certificate[0])), registration}, "/")
	if _, e = parse(code); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	var listener net.Listener = raw
	if public {
		listener = &publicListener{Listener: raw, ctx: ctx, meter: meter, sources: map[string]*trafficWindow{}}
	}
	s := &Service{code, hub, tls.NewListener(listener, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}), cancel, make(chan struct{}), sync.WaitGroup{}, lock}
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
	s.listener.Close()
	<-s.done
	s.wg.Wait()
	if s.lock != nil {
		s.lock.Close()
	}
}
func (s *Service) serve(ctx context.Context) {
	defer close(s.done)
	slots := make(chan bool, 96)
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
	for {
		c, e := s.listener.Accept()
		if e != nil {
			return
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
	c.SetDeadline(time.Now().Add(8 * time.Second))
	var p packet
	if read(c, &p, 8192) != nil {
		return
	}
	if p.Request.Op == "stream" {
		h := s.hub
		h.mu.Lock()
		k := hash(p.Token)
		d, ok := h.db.Devices[k]
		i := h.db.Invites[p.Request.ID]
		now := time.Now().Unix()
		if !ok || i == nil || !i.Room.Relay || !i.Accepted || i.Until <= now || d.Expires <= now || !h.reachable(i, now) || d.ID != i.Source && d.ID != i.Recipient {
			h.mu.Unlock()
			return
		}
		host := d.ID == i.Source
		ch := h.streams[i.ID]
		if ch == nil {
			ch = make(chan struct{})
			h.streams[i.ID] = ch
		}
		h.mu.Unlock()
		if frame(c, true) != nil {
			return
		}
		c.SetDeadline(time.Time{})
		run, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			select {
			case <-ch:
				cancel()
			case <-run.Done():
			}
		}()
		if h.public {
			// The TLS socket belongs to this authenticated account for the
			// rest of the connection. Never take ownership from the request.
			t, ok := c.(*tls.Conn)
			if !ok {
				return
			}
			pc, ok := t.NetConn().(*publicConn)
			if !ok {
				return
			}
			pc.setRelayAccount(d.Owner)
		}
		h.relay.pair(run, p.Request.ID, host, c, d.Owner)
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
	frame(c, v)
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
	d := tls.Dialer{Config: config, NetDialer: &net.Dialer{Timeout: dialLimit}}
	return d.DialContext(ctx, "tcp4", address)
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
	e := frame(c, packet{l.Token, q})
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
