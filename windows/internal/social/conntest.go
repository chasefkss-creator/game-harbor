package social

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"
)

// Answers to "Test my connection", besides linkBusy, linkMonth and
// linkUnreachable. The page owns the wording.
const (
	testOK        = "ok"
	testBackup    = "backup" // only the second port works
	testSignedOut = "signedout"
	testIdentity  = "identity"
	testUnknown   = "unknown"  // reachable, but an older service cannot say more
	testHome      = "home"     // a private or home community answered
	testHomeDown  = "homedown" // it did not
)

// testConnection looks but never touches: no stream, no saved change, and no
// effect on invites, presence or the remembered route.
func (c *Client) testConnection() (string, error) {
	file := filepath.Join(c.Home, "community-login.json")
	if exists(filepath.Join(c.Home, "community-use-online.json")) {
		file = filepath.Join(c.Home, "community-online.json")
	}
	var l login
	data, e := os.ReadFile(file)
	if e == nil {
		e = json.Unmarshal(data, &l)
	}
	if e != nil && !os.IsNotExist(e) {
		return "", errors.New("Unable to read the community login.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	r := online.Load()
	if l.Token != "" && !r.serves(l) {
		conn, e := dialPinned(ctx, l.Address, l.Pin)
		if e == nil {
			conn.Close()
			return testHome, nil
		}
		if errors.Is(e, errIdentity) {
			return testIdentity, nil
		}
		return testHomeDown, nil
	}
	conn, code := r.probe(ctx)
	if conn == nil {
		return code, nil
	}
	defer conn.Close()
	if l.Token == "" {
		return testSignedOut, nil
	}
	v, e := l.exchange(ctx, conn, Request{Op: "capacity"})
	if e != nil {
		if e.Error() == expired.Error() {
			return testSignedOut, nil
		}
		return testUnknown, nil
	}
	switch v.Capacity {
	case "ok":
		return code, nil
	case linkBusy, linkMonth:
		return v.Capacity, nil
	}
	return testUnknown, nil
}

// probe tries both ports at once and returns a connection the caller may use,
// or the reason there is none.
func (r *onlineRoutes) probe(ctx context.Context) (net.Conn, string) {
	type answer struct {
		conn net.Conn
		err  error
	}
	second := make(chan answer, 1)
	backup, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		c, e := dialPinned(backup, r.backup, r.pin)
		second <- answer{c, e}
	}()
	conn, e := dialPinned(ctx, r.address, r.pin)
	if e == nil || errors.Is(e, errIdentity) {
		// The app would stop here too, so the second port cannot change the answer.
		stop()
		if b := <-second; b.conn != nil {
			b.conn.Close()
		}
		if e != nil {
			return nil, testIdentity
		}
		return conn, testOK
	}
	b := <-second
	switch {
	case b.err == nil:
		return b.conn, testBackup
	case errors.Is(b.err, errIdentity):
		return nil, testIdentity
	}
	return nil, linkUnreachable
}
