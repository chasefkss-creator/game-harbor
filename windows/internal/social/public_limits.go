package social

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	publicRegister       = "public-register-v1"
	publicMonthly        = int64(200) << 30
	publicReserve        = int64(16) << 20
	publicPairs          = 8
	publicAccountPairs   = 4
	publicWaiting        = 24
	publicAccountWaiting = 8
	publicControlReserve = int64(10) << 30
	publicRelayAccount   = int64(20) << 30
	// Of the 64 open connections, 16 always stay free for logins and chat.
	publicRelaySockets = 48
	// Refused apps up to Preview 15 redial after 250 ms, which would use up the
	// connection rate that logins need. Their answer is held this long instead,
	// in places of their own. It must stay below their 8 s reply timeout.
	publicHold         = 5 * time.Second
	publicHeld         = 96
	publicHeldBySource = 16
)

var publicLimit = errors.New("This community is at its public service limit. Please try again later.")

// Public signup history is saved in the same transaction as the account.
// Retain only salted source identifiers for the last day of successful signups.
type publicSignup struct {
	Source string
	At     int64
}

// Count failed and successful attempts per source before doing expensive
// account work. The rolling daily limits below count only completed signups.
func (h *Hub) admitSignup(source string, now int64) error {
	if source == "" {
		return denied
	}
	if source == h.uncappedSource {
		return nil
	}
	if h.signupAttempts == nil {
		h.signupAttempts = map[string][]int64{}
	}
	for ip, stamps := range h.signupAttempts {
		if stamps[len(stamps)-1] <= now-60 {
			delete(h.signupAttempts, ip)
		}
	}
	ip := hash(h.registration + "/" + source)
	stamps := h.signupAttempts[ip]
	if len(stamps) >= 10 && stamps[0] > now-60 {
		return errors.New("Wait a minute before creating another account.")
	}
	h.signupAttempts[ip] = append(stamps[max(0, len(stamps)-9):], now)
	return nil
}

func (h *Hub) recordSignup(source string, now int64) error {
	if source == "" {
		return denied
	}
	uncapped := source == h.uncappedSource
	source = hash(h.registration + "/" + source)
	recent := h.db.Signups[:0]
	count := 0
	for _, entry := range h.db.Signups {
		if entry.At <= now-86400 {
			continue
		}
		if entry.Source == source {
			count++
		}
		recent = append(recent, entry)
	}
	if count >= 5 && !uncapped {
		return errors.New("This network has created 5 accounts in the last 24 hours. Link an existing account or try again later.")
	}
	if len(recent) >= 100 {
		return errors.New("Game Harbor has reached 100 new accounts in 24 hours. Link an existing account or try again later.")
	}
	h.db.Signups = append(recent, publicSignup{source, now})
	return nil
}

func (h *Hub) publicAction(me string, q Request) error {
	count := 0
	switch q.Op {
	case "chat":
		for _, t := range h.db.Threads {
			for _, name := range t.Members {
				if name == me {
					count++
				}
			}
		}
		if count >= 24 || len(h.db.Threads) >= 256 {
			return publicLimit
		}
	case "invite":
		for _, i := range h.db.Invites {
			if i.From == me {
				count++
			}
		}
		if count >= 8 || len(h.db.Invites) >= 96 {
			return publicLimit
		}
	case "request":
		for _, rel := range h.db.Users[me].Relations {
			if rel == "sent" {
				count++
			}
		}
		if count >= 8 {
			return publicLimit
		}
	}
	return nil
}

// Reserve outbound bytes durably BEFORE use. A crash sacrifices any remaining
// credit in the current block. The meter is below TLS so replies, handshakes
// and both relay directions all share one allowance.
type publicUsage struct {
	Month    string
	Reserved int64
	Accounts map[string]int64 `json:",omitempty"`
	Check    string
}
type publicMeter struct {
	mu            sync.Mutex
	file, seal    string
	usage         publicUsage
	credit        int64
	accountCredit map[string]int64
	failed        bool
}

func (m *publicMeter) check(u publicUsage) string {
	// Empty account tables preserve the pre-quota ledger on upgrade.
	raw := fmt.Sprintf("%s/%s/%d", m.seal, u.Month, u.Reserved)
	if len(u.Accounts) > 0 {
		b, _ := json.Marshal(u.Accounts)
		raw += "/" + string(b)
	}
	return hash(raw)
}
func (m *publicMeter) commit(u publicUsage) error {
	u.Check = m.check(u)
	if err := save(m.file, u); err != nil {
		return err
	}
	if err := syncPublicDir(filepath.Dir(m.file)); err != nil {
		return err
	}
	m.usage = u
	return nil
}
func openMeter(root, seal string, now time.Time, fresh bool) (*publicMeter, error) {
	m := &publicMeter{file: filepath.Join(root, "public-usage.json"), seal: seal}
	month := now.UTC().Format("2006-01")
	if fresh {
		if err := m.commit(publicUsage{Month: month}); err != nil {
			return nil, err
		}
		return m, nil
	}
	b, e := os.ReadFile(m.file)
	if e != nil {
		return nil, e
	}
	if json.Unmarshal(b, &m.usage) != nil || m.usage.Check != m.check(m.usage) || m.usage.Month > month || m.usage.Reserved < 0 || m.usage.Reserved > publicMonthly {
		return nil, errors.New("Public usage ledger invalid. Restore service storage before restarting.")
	}
	for _, n := range m.usage.Accounts {
		if n < 0 || n > publicRelayAccount {
			return nil, errors.New("Public relay usage invalid. Restore service storage before restarting.")
		}
	}
	return m, nil
}
func (m *publicMeter) charge(now time.Time, n int64) bool {
	return m.chargeFor(now, n, "")
}

// Relay bytes are charged to the receiving account and to the service, with
// the last 10 GiB reserved for logins, chat and other non-game traffic.
// Reserve both balances in a single durable write before allowing the packet.
func (m *publicMeter) chargeFor(now time.Time, n int64, account string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	month := now.UTC().Format("2006-01")
	if m.failed || month < m.usage.Month || n < 0 || n > publicMonthly {
		return false
	}
	if n == 0 {
		return true
	}
	next := m.usage
	if month > next.Month {
		next = publicUsage{Month: month}
		m.credit = 0
		m.accountCredit = nil
	}
	var global, personal int64
	if account != "" {
		if next.Reserved-m.credit+n > publicMonthly-publicControlReserve {
			return false
		}
		if need := n - m.accountCredit[account]; need > 0 {
			personal = min(max(publicReserve, need), publicRelayAccount-next.Accounts[account])
			if personal < need {
				return false
			}
		}
	}
	if need := n - m.credit; need > 0 {
		global = min(max(publicReserve, need), publicMonthly-next.Reserved)
		if global < need {
			return false
		}
	}
	if personal > 0 || global > 0 {
		next.Reserved += global
		if personal > 0 {
			if next.Accounts == nil {
				next.Accounts = map[string]int64{}
			}
			next.Accounts[account] += personal
		}
		if m.commit(next) != nil {
			m.failed = true
			return false
		}
	}
	m.credit += global - n
	if account != "" {
		if m.accountCredit == nil {
			m.accountCredit = map[string]int64{}
		}
		m.accountCredit[account] += personal - n
	}
	return true
}

func (m *publicMeter) relayAccount(owner string) string {
	return hash(m.seal + "/relay/" + owner)
}

// spent reports whether the month's play allowance is used up for the service
// or any of the owners. Less than one relay write left counts as used up, so a
// pair that could not deliver anything is never admitted.
func (m *publicMeter) spent(now time.Time, owners ...string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	month := now.UTC().Format("2006-01")
	if m.failed || month < m.usage.Month {
		return true
	}
	if month > m.usage.Month {
		return false
	}
	if publicMonthly-publicControlReserve-m.usage.Reserved+m.credit < copyBuffer {
		return true
	}
	for _, owner := range owners {
		a := m.relayAccount(owner)
		if publicRelayAccount-m.usage.Accounts[a]+m.accountCredit[a] < copyBuffer {
			return true
		}
	}
	return false
}

type trafficWindow struct {
	uncapped          bool
	epoch             int64
	count, open, held int
	next              time.Time
}

func (w *trafficWindow) roll(epoch int64) {
	if w.epoch != epoch {
		w.epoch = epoch
		w.count = 0
	}
}

type publicListener struct {
	net.Listener
	ctx            context.Context
	meter          *publicMeter
	mu             sync.Mutex
	global         trafficWindow
	sources        map[string]*trafficWindow
	uncappedSource string
}

func (l *publicListener) admit(ip string, now time.Time) *trafficWindow {
	l.mu.Lock()
	defer l.mu.Unlock()
	epoch := now.Unix() / 10
	if l.global.epoch != epoch {
		for k, s := range l.sources {
			if s.open == 0 && s.held == 0 && s.epoch < epoch-1 {
				delete(l.sources, k)
			}
		}
		l.global.roll(epoch)
	}
	if l.global.open >= 64 || l.global.count >= 300 {
		return nil
	}
	s := l.sources[ip]
	if s == nil {
		s = &trafficWindow{uncapped: ip != "" && ip == l.uncappedSource}
		l.sources[ip] = s
	}
	s.roll(epoch)
	if !s.uncapped && (s.open >= 12 || s.count >= 40) {
		return nil
	}
	s.count++
	s.open++
	l.global.count++
	l.global.open++
	return s
}
func (l *publicListener) Accept() (net.Conn, error) { return l.accept(l.Listener) }

// publicDoor is another address of the same service, under the same limits.
type publicDoor struct {
	net.Listener
	shared *publicListener
}

func (d publicDoor) Accept() (net.Conn, error) { return d.shared.accept(d.Listener) }

func (l *publicListener) accept(from net.Listener) (net.Conn, error) {
	for {
		c, e := from.Accept()
		if e != nil {
			return nil, e
		}
		source := l.admit(c.RemoteAddr().(*net.TCPAddr).IP.String(), time.Now())
		if source == nil {
			c.Close()
			continue
		}
		return &publicConn{Conn: c, parent: l, source: source}, nil
	}
}

type publicConn struct {
	net.Conn
	parent  *publicListener
	source  *trafficWindow
	once    sync.Once
	account string // protected by parent.mu
	held    bool   // protected by parent.mu
}

func (c *publicConn) setRelayAccount(owner string) {
	c.parent.mu.Lock()
	defer c.parent.mu.Unlock()
	c.account = c.parent.meter.relayAccount(owner)
}

// hold moves a refused connection out of the places that logins and games use.
// It reports false when there is no place left to hold it.
func (c *publicConn) hold() bool {
	l := c.parent
	l.mu.Lock()
	defer l.mu.Unlock()
	if c.held || l.global.held >= publicHeld || (!c.source.uncapped && c.source.held >= publicHeldBySource) {
		return false
	}
	c.held = true
	c.source.open--
	l.global.open--
	c.source.held++
	l.global.held++
	return true
}

func (c *publicConn) Close() error {
	c.once.Do(func() {
		c.parent.mu.Lock()
		defer c.parent.mu.Unlock()
		if c.held {
			c.source.held--
			c.parent.global.held--
			return
		}
		c.source.open--
		c.parent.global.open--
	})
	return c.Conn.Close()
}
func (c *publicConn) Write(b []byte) (int, error) {
	l := c.parent
	l.mu.Lock()
	account := c.account
	now := time.Now()
	start := now
	if l.global.next.After(start) {
		start = l.global.next
	}
	if !c.source.uncapped && c.source.next.After(start) {
		start = c.source.next
	}
	// Each TCP source can send up to 1 MiB/s, shared budget 4 MiB/s.
	cost := time.Duration(len(b)) * time.Second
	l.global.next = start.Add(cost / (4 << 20))
	if !c.source.uncapped {
		c.source.next = start.Add(cost / (1 << 20))
	}
	l.mu.Unlock()
	if wait := time.Until(start); wait > 0 {
		select {
		case <-l.ctx.Done():
			return 0, net.ErrClosed
		case <-time.After(wait):
		}
	}
	if !l.meter.chargeFor(time.Now(), int64(len(b)), account) {
		return 0, publicLimit
	}
	return c.Conn.Write(b)
}

// A host may provision a certificate before deploying the public binary.
// An explicit one-time marker is required for existing keys. Never convert
// an existing community database, even if the marker is present.
func preparePublic(root string) (credentials, *publicMeter, error) {
	exists := func(name string) bool { _, e := os.Lstat(filepath.Join(root, name)); return !os.IsNotExist(e) }
	hasKey := exists("service-key.json")
	if !hasKey && (exists("community.json") || exists("public-usage.json")) {
		return credentials{}, nil, denied
	}
	k, e := keys(root)
	if e != nil {
		return k, nil, e
	}
	fresh := !k.Public
	if fresh {
		if exists("community.json") || exists("public-usage.json") {
			return k, nil, errors.New("Public signup requires a separate empty data directory.")
		}
		if hasKey {
			marker := filepath.Join(root, "allow-public-init")
			st, err := os.Lstat(marker)
			if err != nil || !st.Mode().IsRegular() || st.Size() != 0 {
				return k, nil, errors.New("Refusing to enable public signup with private credentials.")
			}
			if err = os.Remove(marker); err != nil {
				return k, nil, err
			}
		}
		k.Register = secret()
		k.Public = true
		if err := save(filepath.Join(root, "service-key.json"), k); err != nil {
			return k, nil, err
		}
	}
	if len(k.Register) < 20 {
		return k, nil, denied
	}
	m, e := openMeter(root, k.Register, time.Now(), fresh)
	return k, m, e
}
