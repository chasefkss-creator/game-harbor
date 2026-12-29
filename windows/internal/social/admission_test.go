package social

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// seat reserves a place on a public relay and discards the socket.
func seat(t *testing.T, r *Relay, id string, side int, owner, peer string, join bool) (*pair, error) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	return r.reserve(id, side, a, owner, peer, join)
}
func seated(t *testing.T, r *Relay, id string, side int, owner string) *pair {
	t.Helper()
	p, err := seat(t, r, id, side, owner, "", false)
	if err != nil {
		t.Fatal(id, side, err)
	}
	return p
}
func fillHosts(t *testing.T, r *Relay) (hosts []*pair) {
	t.Helper()
	for i := range publicWaiting {
		hosts = append(hosts, seated(t, r, fmt.Sprint("idle", i), 0, fmt.Sprint("host", i)))
		time.Sleep(time.Second)
	}
	return hosts
}

func TestPeerDataWaitsForAcknowledgement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		host, _ := connect(t.Context(), &r, "a", true)
		if _, err := io.WriteString(host, "early "); err != nil {
			t.Fatal(err)
		}
		guest, server := net.Pipe()
		p, err := r.reserve("a", 1, server, "", "", true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(host, "eager"); err != nil {
			t.Fatal(err)
		}
		guest.SetReadDeadline(time.Now().Add(time.Second))
		if n, err := guest.Read(make([]byte, 1)); n != 0 || err == nil {
			t.Fatal("peer data arrived before the acknowledgement")
		}
		if ready, _, _ := r.status("a"); ready {
			t.Fatal("ready before the guest was told")
		}
		go r.serve(t.Context(), p, 1, server)
		expect(t, guest, "early eager")
		guest.Close()
	})
}

func TestReleaseKeepsWaitingPeerAndItsData(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		host, result := connect(t.Context(), &r, "a", true)
		if _, err := io.WriteString(host, "early"); err != nil {
			t.Fatal(err)
		}
		p, err := seat(t, &r, "a", 1, "", "", true)
		if err != nil {
			t.Fatal(err)
		}
		r.release(p, 1)
		guest, _ := connect(t.Context(), &r, "a", false)
		expect(t, guest, "early")
		guest.Close()
		expectResult(t, result, nil)

		// A host whose own time ran out meanwhile must not wait for ever.
		_, result = connect(t.Context(), &r, "a", true)
		time.Sleep(pairTimeout - time.Second)
		if p, err = seat(t, &r, "a", 1, "", "", true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		r.release(p, 1)
		expectResult(t, result, ErrPairTimeout)

		p = seated(t, &r, "alone", 0, "")
		r.release(p, 0)
		if len(r.pairs) != 0 {
			t.Fatal("released place still held")
		}
	})
}

func TestJoiningGuestTakesLongestWaitingHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := Relay{limit: publicPairs}
		hosts := fillHosts(t, &r)
		// The first host has a guest now, so the second waits longest alone.
		seated(t, &r, "idle0", 1, "friend")
		if _, err := seat(t, &r, "new", 0, "newhost", "", false); !errors.Is(err, ErrFull) {
			t.Fatal("a host displaced someone", err)
		}
		if _, err := seat(t, &r, "new", 1, "newguest", "newhost", false); !errors.Is(err, ErrFull) {
			t.Fatal("an idle UDP guest displaced someone", err)
		}
		if _, _, failure := r.status("new"); failure != "" {
			t.Fatal("idle apps reported as a problem while a player could still join", failure)
		}
		if !r.room("newguest") {
			t.Fatal("no room for a player who would get one")
		}
		if _, err := seat(t, &r, "new", 1, "newguest", "newhost", true); err != nil {
			t.Fatal(err)
		}
		for i, p := range hosts {
			if p.ended != (i == 1) {
				t.Fatalf("host %d ended = %v", i, p.ended)
			}
		}
		if _, _, failure := r.status("idle1"); failure != "" {
			t.Fatal("an invite that still works was reported busy", failure)
		}
		// The displaced host redials first and must not undo the exchange.
		if _, err := seat(t, &r, "idle1", 0, "host1", "", false); !errors.Is(err, ErrFull) {
			t.Fatal("displaced host came straight back", err)
		}
		if p := seated(t, &r, "new", 0, "newhost"); !p.admitPacket() {
			t.Fatal("game could not start")
		}
	})
}

func TestAccountLimitReclaimsOnlyOwnHosts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := Relay{limit: publicPairs}
		seated(t, &r, "stranger", 0, "other")
		time.Sleep(time.Second)
		// All eight places of this account are guests: nothing of its own to give.
		for i := range publicAccountWaiting {
			seated(t, &r, fmt.Sprint("guest", i), 1, "alex")
		}
		if _, err := seat(t, &r, "join", 1, "alex", "sam", true); !errors.Is(err, ErrFull) {
			t.Fatal("reclaimed a place that frees nothing", err)
		}
		if r.pairs["stranger"] == nil {
			t.Fatal("displaced a stranger for an account limit")
		}
		r.CloseInvite("guest0")
		own := seated(t, &r, "own", 0, "alex")
		if _, err := seat(t, &r, "join", 1, "alex", "sam", true); err != nil || !own.ended || r.pairs["stranger"] == nil {
			t.Fatal("own idle host not reclaimed", err)
		}
	})
}

// Preview 15 opens both sides of a UDP invite as soon as it is accepted.
func TestJoiningGuestPassesUnusedPairs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := Relay{limit: publicPairs}
		pairs := map[int]*pair{}
		for i := range publicWaiting/2 - 1 {
			seated(t, &r, fmt.Sprint(i), 0, fmt.Sprint("h", i))
			pairs[i] = seated(t, &r, fmt.Sprint(i), 1, fmt.Sprint("g", i))
			time.Sleep(time.Second)
		}
		pairs[0].admitPacket() // this one is a real game that went quiet
		time.Sleep(time.Hour)
		alone := []*pair{seated(t, &r, "alone0", 0, "a0"), seated(t, &r, "alone1", 0, "a1")}
		join := func(id string) error {
			_, err := seat(t, &r, id, 1, "guest"+id, "host"+id, true)
			return err
		}
		for _, id := range []string{"x", "y", "z"} {
			if err := join(id); err != nil {
				t.Fatal(id, err)
			}
		}
		if !alone[0].ended || !alone[1].ended {
			t.Fatal("hosts alone must go first")
		}
		for i, p := range pairs {
			if p.ended != (i == 1) {
				t.Fatalf("pair %d ended = %v", i, p.ended)
			}
		}

		// A pair that has only just met is a game about to start.
		r = Relay{limit: publicPairs}
		for i := range publicWaiting / 2 {
			seated(t, &r, fmt.Sprint(i), 0, fmt.Sprint("h", i))
			seated(t, &r, fmt.Sprint(i), 1, fmt.Sprint("g", i))
		}
		if err := join("early"); !errors.Is(err, ErrFull) {
			t.Fatal("displaced a game that was starting", err)
		}
		if _, _, failure := r.status("early"); failure != linkBusy {
			t.Fatal("a player who was refused must be told", failure)
		}
		time.Sleep(unusedPair + time.Second)
		if err := join("early"); err != nil {
			t.Fatal(err)
		}
	})
}

func TestQuietPairsAndActiveLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := Relay{limit: publicPairs}
		var quiet []*pair
		for i := range publicWaiting / 2 {
			seated(t, &r, fmt.Sprint(i), 0, fmt.Sprint("h", i))
			p := seated(t, &r, fmt.Sprint(i), 1, fmt.Sprint("g", i))
			p.admitPacket()
			quiet = append(quiet, p)
			time.Sleep(20 * time.Second)
		}
		time.Sleep(time.Hour)
		// Every waiting place belongs to a quiet pair. None may be taken.
		if _, err := seat(t, &r, "new", 1, "guest", "host", true); !errors.Is(err, ErrFull) {
			t.Fatal(err)
		}
		for _, p := range quiet {
			if p.ended {
				t.Fatal("quiet pair reclaimed")
			}
		}
		r.CloseInvite("11")
		seated(t, &r, "new", 0, "host")
		for _, p := range quiet[:publicPairs] {
			if !p.admitPacket() {
				t.Fatal("quiet game could not resume")
			}
		}
		if _, err := seat(t, &r, "new", 1, "guest", "host", true); !errors.Is(err, ErrFull) {
			t.Fatal("completing a pair passed the active limit", err)
		}
		// A join that cannot play must not cost anyone a place.
		for i := 0; ; i++ {
			if _, err := seat(t, &r, fmt.Sprint("fill", i), 0, fmt.Sprint("fill", i), "", false); err != nil {
				break
			}
		}
		n := len(r.pairs)
		if _, err := seat(t, &r, "late", 1, "late", "later", true); !errors.Is(err, ErrFull) || len(r.pairs) != n {
			t.Fatal("displaced a host for a game that cannot start", err)
		}
	})
}

func TestRelayLeavesConnectionsForLogins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := Relay{limit: publicPairs}
		for i := range 4 {
			seated(t, &r, fmt.Sprint("game", i), 0, fmt.Sprint("a", i))
			if !seated(t, &r, fmt.Sprint("game", i), 1, fmt.Sprint("b", i)).admitPacket() {
				t.Fatal("cannot start")
			}
		}
		fillHosts(t, &r)
		for i := range publicWaiting {
			seat(t, &r, fmt.Sprint("idle", i), 1, fmt.Sprint("guest", i), "", false)
		}
		if n := r.tallyLocked(time.Now(), ""); n.sockets != publicRelaySockets {
			t.Fatal("relay holds", n.sockets)
		}
	})
}

func TestHostWithoutGameIsOffline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, c := range []struct {
			name, guestSays, hostSays, first, want string
		}{
			{"game down", "hello", "", "host", linkOffline},
			{"guest left", "hello", "", "guest", ""},
			{"game ended", "hello", "bye", "host", ""},
			{"nobody joined yet", "", "", "host", ""},
		} {
			var r Relay
			host, hostResult := connect(t.Context(), &r, "a", true)
			guest, _ := connect(t.Context(), &r, "a", false)
			if c.guestSays != "" {
				send(t, guest, host, c.guestSays)
			}
			if c.hostSays != "" {
				send(t, host, guest, c.hostSays)
			}
			synctest.Wait()
			if c.first == "host" {
				host.Close()
			} else {
				guest.Close()
			}
			expectResult(t, hostResult, nil)
			synctest.Wait()
			if _, _, failure := r.status("a"); failure != c.want {
				t.Fatalf("%s: %q", c.name, failure)
			}
			host, _ = connect(t.Context(), &r, "a", true)
			if _, _, failure := r.status("a"); failure != "" {
				t.Fatal("a new attempt kept", failure)
			}
			host.Close()
			guest.Close()
			synctest.Wait()
		}
	})
}

func TestAdmissionRace(t *testing.T) {
	r := Relay{limit: publicPairs, stats: &publicStats{days: map[string]*publicDay{}}}
	var wg sync.WaitGroup
	for i := range 60 {
		for side := range 2 {
			for range 2 { // the second is a duplicate
				wg.Go(func() {
					a, b := net.Pipe()
					defer b.Close()
					id := fmt.Sprint(i)
					p, err := r.reserve(id, side, a, fmt.Sprint(side, "-", i%10), fmt.Sprint(1-side, "-", i%10), side == 1)
					if err != nil {
						a.Close()
						return
					}
					if i%7 == 0 {
						r.release(p, side)
						a.Close()
						return
					}
					go func() { b.Write([]byte("x")); io.CopyN(io.Discard, b, 1); b.Close() }()
					r.serve(t.Context(), p, side, a)
				})
			}
		}
		wg.Go(func() {
			r.mu.Lock()
			n := r.tallyLocked(time.Now(), "")
			r.mu.Unlock()
			if n.active > publicPairs || n.sockets > publicRelaySockets {
				t.Error("over the limit", n)
			}
			r.status(fmt.Sprint(i))
			r.room("0-1")
		})
	}
	time.Sleep(300 * time.Millisecond)
	for i := range 60 {
		r.CloseInvite(fmt.Sprint(i))
	}
	wg.Wait()
	if len(r.pairs) != 0 {
		t.Fatal("places leaked", len(r.pairs))
	}
}
