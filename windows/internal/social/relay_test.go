package social

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

// Tests run in synctest bubbles: time is virtual, synctest.Wait lets the relay
// settle, and a leaked relay goroutine fails the test.

func connect(ctx context.Context, r *Relay, id string, host bool) (net.Conn, <-chan error) {
	client, server := net.Pipe()
	result := make(chan error, 1)
	go func() { result <- r.Pair(ctx, id, host, server) }()
	synctest.Wait()
	return client, result
}

func send(t *testing.T, from, to net.Conn, msg string) {
	t.Helper()
	wrote := make(chan error, 1)
	go func() {
		_, err := io.WriteString(from, msg)
		wrote <- err
	}()
	expect(t, to, msg)
	if err := <-wrote; err != nil {
		t.Fatalf("write %q: %v", msg, err)
	}
}

func expect(t *testing.T, c net.Conn, want string) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(time.Second))
	defer c.SetReadDeadline(time.Time{})
	got := make([]byte, len(want))
	if _, err := io.ReadFull(c, got); err != nil {
		t.Fatalf("read %q: %v", want, err)
	}
	if string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func expectClosed(t *testing.T, c net.Conn) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("read error = %v, want EOF", err)
	}
}

func expectResult(t *testing.T, result <-chan error, want error) {
	t.Helper()
	select {
	case err := <-result:
		if !errors.Is(err, want) {
			t.Fatalf("Pair error = %v, want %v", err, want)
		}
	case <-time.After(time.Second):
		t.Fatal("Pair did not return")
	}
}

func TestRelaysBothDirections(t *testing.T) {
	for _, hostFirst := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			var r Relay
			a, aResult := connect(t.Context(), &r, "a", hostFirst)
			b, bResult := connect(t.Context(), &r, "a", !hostFirst)
			send(t, a, b, "handshake")
			send(t, b, a, "status")

			// An active session outlives the pairing timeout.
			time.Sleep(2 * pairTimeout)
			send(t, a, b, "still here")

			a.Close()
			expectClosed(t, b)
			expectResult(t, aResult, nil)
			expectResult(t, bResult, nil)
		})
	}
}

func TestInvitesAreIsolated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		hostA, _ := connect(t.Context(), &r, "a", true)
		hostB, _ := connect(t.Context(), &r, "b", true)
		guestB, _ := connect(t.Context(), &r, "b", false)
		guestA, _ := connect(t.Context(), &r, "a", false)
		send(t, guestA, hostA, "for a")
		send(t, guestB, hostB, "for b")

		r.CloseInvite("a")
		expectClosed(t, hostA)
		send(t, hostB, guestB, "b survives")
		hostB.Close()
	})
}

func TestEarlyDataIsDeliveredInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		guest, _ := connect(t.Context(), &r, "a", false)
		for _, s := range []string{"one ", "two "} {
			if _, err := io.WriteString(guest, s); err != nil {
				t.Fatal(err)
			}
		}
		// Pipe.Write returns as soon as Read copies the bytes. Wait for both
		// packets to enter the early buffer before connecting the other side.
		// Otherwise a concurrent flush can hold the output mutex while the
		// connect helper waits for quiescence before starting the reader.
		synctest.Wait()
		host, _ := connect(t.Context(), &r, "a", true)
		expect(t, host, "one two ")
		send(t, guest, host, "three")
		guest.Close()
	})
}

func TestDuplicateRoleRejected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		host, _ := connect(t.Context(), &r, "a", true)
		dupHost, result := connect(t.Context(), &r, "a", true)
		expectResult(t, result, ErrDuplicate)
		expectClosed(t, dupHost)

		guest, _ := connect(t.Context(), &r, "a", false)
		dupGuest, result := connect(t.Context(), &r, "a", false)
		expectResult(t, result, ErrDuplicate)
		expectClosed(t, dupGuest)

		send(t, host, guest, "original session")
		host.Close()
	})
}

func TestReconnectAfterDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		for range 3 {
			// Disconnecting while waiting frees the slot too.
			waiting, result := connect(t.Context(), &r, "a", true)
			waiting.Close()
			expectResult(t, result, nil)

			host, _ := connect(t.Context(), &r, "a", true)
			guest, _ := connect(t.Context(), &r, "a", false)
			send(t, host, guest, "hello")
			guest.Close()
			expectClosed(t, host)
		}
	})
}

func TestPairTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		start := time.Now()
		host, result := connect(t.Context(), &r, "a", true)
		if err := <-result; !errors.Is(err, ErrPairTimeout) {
			t.Fatalf("Pair error = %v", err)
		}
		if got := time.Since(start); got != pairTimeout {
			t.Fatalf("waited %v, want %v", got, pairTimeout)
		}
		expectClosed(t, host)
	})
}

func TestCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		ctx, cancel := context.WithCancel(t.Context())
		waiting, waitingResult := connect(ctx, &r, "waiting", true)
		host, hostResult := connect(ctx, &r, "active", true)
		guest, guestResult := connect(t.Context(), &r, "active", false)

		cancel()
		expectClosed(t, waiting)
		expectClosed(t, host)
		expectClosed(t, guest)
		expectResult(t, waitingResult, context.Canceled)
		expectResult(t, hostResult, context.Canceled)
		expectResult(t, guestResult, nil) // its own context is still live
	})
}

func TestCloseInvite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		r.CloseInvite("unknown")

		waiting, result := connect(t.Context(), &r, "a", false)
		r.CloseInvite("a")
		expectClosed(t, waiting)
		expectResult(t, result, ErrRevoked)

		host, hostResult := connect(t.Context(), &r, "a", true)
		guest, guestResult := connect(t.Context(), &r, "a", false)
		// Leave a relay write blocked on a guest that is not reading.
		if _, err := io.WriteString(host, "unread"); err != nil {
			t.Fatal(err)
		}
		r.CloseInvite("a")
		expectResult(t, hostResult, ErrRevoked)
		expectResult(t, guestResult, ErrRevoked)
		expectClosed(t, host)
		expectClosed(t, guest)
	})
}

func TestStalledPeerEndsSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		host, hostResult := connect(t.Context(), &r, "a", true)
		_, guestResult := connect(t.Context(), &r, "a", false)
		if _, err := io.WriteString(host, "never read"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(writeTimeout)
		expectResult(t, hostResult, nil)
		expectResult(t, guestResult, nil)
	})
}

func TestPairLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		for i := range maxPairs {
			connect(t.Context(), &r, strconv.Itoa(i), true)
		}
		extra, result := connect(t.Context(), &r, "extra", true)
		expectResult(t, result, ErrFull)
		expectClosed(t, extra)

		// Guests can still complete existing pairs, and closing frees a slot.
		_, guestResult := connect(t.Context(), &r, "0", false)
		r.CloseInvite("0")
		expectResult(t, guestResult, ErrRevoked)
		_, result = connect(t.Context(), &r, "extra", true)
		r.CloseInvite("extra")
		expectResult(t, result, ErrRevoked)

		for i := range maxPairs {
			r.CloseInvite(strconv.Itoa(i))
		}
	})
}

func TestInvalidInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r Relay
		if err := r.Pair(t.Context(), "a", true, nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("nil conn error = %v", err)
		}
		client, result := connect(t.Context(), &r, "", true)
		expectResult(t, result, ErrInvalid)
		expectClosed(t, client)
	})
}
