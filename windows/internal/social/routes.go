package social

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	dialLimit   = 4 * time.Second // for all routes together
	backupDelay = 1500 * time.Millisecond
	routeMemory = 10 * time.Minute
)

// onlineRoutes is the built-in public service and its two ports. Some networks
// block the usual one. Both lead to the same service with the same certificate.
type onlineRoutes struct {
	address, backup, pin string

	mu    sync.Mutex
	until time.Time // start with the backup until then, because it worked
}

// Only tests replace this. No setting, code or saved login can.
var online atomic.Pointer[onlineRoutes]

func init() {
	l, e := parse(PublicCommunity)
	if e != nil {
		panic(e)
	}
	host, _, _ := net.SplitHostPort(l.Address)
	online.Store(&onlineRoutes{address: l.Address, backup: net.JoinHostPort(host, "443"), pin: l.Pin})
}

func (r *onlineRoutes) serves(l login) bool { return l.Address == r.address && l.Pin == r.pin }

func (r *onlineRoutes) order() [2]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Now().Before(r.until) {
		return [2]string{r.backup, r.address}
	}
	return [2]string{r.address, r.backup}
}
func (r *onlineRoutes) worked(route string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if route != r.backup {
		r.until = time.Time{}
	} else if now := time.Now(); !now.Before(r.until) {
		// Not extended by later calls, so the usual port gets another chance.
		r.until = now.Add(routeMemory)
	}
}
func (r *onlineRoutes) forget() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.until = time.Time{}
}

// dial returns the first route that proves it is Game Harbor and closes the
// other. The second starts when the first fails or is slow. A wrong certificate
// is an answer, not an outage, so it never starts another attempt.
func (r *onlineRoutes) dial(parent context.Context) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(parent, dialLimit)
	defer cancel()
	type attempt struct {
		route string
		conn  net.Conn
		err   error
	}
	order := r.order()
	results := make(chan attempt, len(order))
	started, pending := 0, 0
	start := func() {
		route := order[started]
		started++
		pending++
		go func() {
			c, e := dialPinned(ctx, route, r.pin)
			results <- attempt{route, c, e}
		}()
	}
	start()
	slow := time.NewTimer(backupDelay)
	defer slow.Stop()
	var failure error
	for {
		select {
		case <-slow.C:
			if started < len(order) {
				start()
			}
		case a := <-results:
			pending--
			if a.err == nil {
				r.worked(a.route)
				go func() {
					for range pending {
						if late := <-results; late.conn != nil {
							late.conn.Close()
						}
					}
				}()
				return a.conn, nil
			}
			if parent.Err() != nil {
				failure = parent.Err()
			} else {
				if a.route == r.backup {
					r.forget()
				}
				if failure == nil || errors.Is(a.err, errIdentity) {
					failure = a.err
				}
			}
			if pending > 0 {
				continue
			}
			if started == len(order) || parent.Err() != nil || errors.Is(failure, errIdentity) {
				return nil, failure
			}
			start()
		}
	}
}
