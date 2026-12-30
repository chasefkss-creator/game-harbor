package social

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Only the two supported dedicated servers use framed datagrams. The host
// chooses its own local running server. Nothing in a frame can select a target.
func udpGame(game string) bool { return game == "Project Zomboid" || game == "Palworld" }

type gamePort struct {
	sock *net.UDPConn
	mu   sync.Mutex
	peer *net.UDPAddr
}

func (b *bridge) openPorts(game, dest string) error {
	count := 1
	if game == "Project Zomboid" {
		count = 2
	}
	if dest == "" && count == 2 {
		var last error
		for port := 16261; port < 16300; port += 2 {
			first, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
			if err != nil {
				last = err
				continue
			}
			second, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port + 1})
			if err != nil {
				first.Close()
				last = err
				continue
			}
			b.ports = []*gamePort{{sock: first}, {sock: second}}
			return nil
		}
		return last
	}
	for idx := 0; idx < count; idx++ {
		var sock *net.UDPConn
		var e error
		if dest == "" {
			port := 0
			sock, e = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		} else {
			addr, err := net.ResolveUDPAddr("udp4", dest)
			if err != nil {
				return err
			}
			addr.Port += idx
			sock, e = net.DialUDP("udp4", nil, addr)
			if e == nil {
				if e = reportGamePortClosed(sock); e != nil {
					sock.Close()
				}
			}
		}
		if e != nil {
			return e
		}
		b.ports = append(b.ports, &gamePort{sock: sock})
	}
	return nil
}

// Packets wait here while a guest's relay connection opens. When it is full new
// ones are dropped, as a network would.
const (
	maxQueued     = 256
	maxQueuedData = 256 << 10
)

type datagram struct {
	frame []byte // port index, length, then the game's packet
	at    time.Time
}

// pump reads one local port for as long as the bridge lives. It never waits for
// the relay. A packet without a frame says that the host's game is not there.
func (b *bridge) pump(ctx context.Context, idx byte, p *gamePort) {
	buf := make([]byte, 65510)
	buf[0] = idx
	for {
		n, peer, err := p.sock.ReadFromUDP(buf[3:])
		if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			// The game at the other end closed its port. A guest's may return.
			if !b.guest {
				select {
				case b.queue <- datagram{}:
				default:
				}
			}
			if !pause(ctx, 50*time.Millisecond) {
				return
			}
			continue
		}
		if b.guest {
			if !peer.IP.IsLoopback() {
				continue
			}
			p.mu.Lock()
			p.peer = peer
			p.mu.Unlock()
		}
		if b.held.Load() > maxQueuedData {
			continue
		}
		binary.BigEndian.PutUint16(buf[1:3], uint16(n))
		d := datagram{bytes.Clone(buf[:n+3]), time.Now()}
		b.held.Add(int64(len(d.frame)))
		select {
		case b.queue <- d:
		default:
			b.held.Add(-int64(len(d.frame)))
		}
	}
}

func (b *bridge) forwardUDP(ctx context.Context, l login, id string) {
	again := b.redial()
	var first datagram
	for {
		// A guest calls only when its game has something to say.
		for b.guest && (first.frame == nil || time.Since(first.at) > b.pace.fresh) {
			select {
			case <-ctx.Done():
				return
			case first = <-b.queue:
				b.held.Add(-int64(len(first.frame)))
			}
		}
		failed := b.udpSession(ctx, l, id, &first)
		if !pause(ctx, again.next(failed)) {
			return
		}
	}
}

// udpSession carries every port of the game over one relay connection. It
// returns true if that never worked. first is cleared once it is sent.
func (b *bridge) udpSession(ctx context.Context, l login, id string, first *datagram) bool {
	b.dialling()
	remote, explains, refused := b.stream(ctx, l, id)
	if remote == nil {
		b.refused(refused)
		return true
	}
	defer remote.Close()
	stop := context.AfterFunc(ctx, func() { remote.Close() })
	defer stop()
	opened := time.Now()
	b.relayed(linkWaiting)
	if !b.guest {
		// Whatever the game sent between sessions was for someone who left.
		for len(b.queue) > 0 {
			b.held.Add(-int64(len((<-b.queue).frame)))
		}
	}
	var heard, quiet, gone atomic.Bool
	var last atomic.Int64 // when a packet last passed, since opened
	done := make(chan struct{})
	var writer sync.WaitGroup
	writer.Go(func() {
		defer remote.Close()
		var silence <-chan time.Time
		var timer *time.Timer
		if b.guest {
			timer = time.NewTimer(b.pace.idle)
			defer timer.Stop()
			silence = timer.C
		}
		write := func(d datagram) bool {
			// A blocked dial or write may have outlasted the packet's useful
			// lifetime. Don't replay old game input on the new connection.
			if b.guest && time.Since(d.at) > b.pace.fresh {
				return true
			}
			remote.SetWriteDeadline(time.Now().Add(8 * time.Second))
			last.Store(int64(time.Since(opened)))
			_, e := remote.Write(d.frame)
			return e == nil
		}
		if first.frame != nil {
			d := *first
			*first = datagram{}
			if !write(d) {
				return
			}
		}
		for {
			select {
			case <-done:
				return
			case d := <-b.queue:
				b.held.Add(-int64(len(d.frame)))
				if d.frame == nil {
					gone.Store(true)
					return
				}
				if !write(d) {
					return
				}
			case <-silence:
				left := b.pace.idle - (time.Since(opened) - time.Duration(last.Load()))
				if left <= 0 {
					quiet.Store(true)
					return
				}
				timer.Reset(left)
			}
		}
	})
	lost := b.receive(remote, func() {
		last.Store(int64(time.Since(opened)))
		if !heard.Swap(true) {
			b.set(linkReady)
		}
	})
	close(done)
	remote.Close()
	writer.Wait()
	switch {
	case ctx.Err() != nil:
		return false
	case lost || gone.Load():
		b.set(linkOffline)
		return true
	case heard.Load() || quiet.Load():
		b.ended()
		return false
	}
	return b.unpaired(opened, explains)
}

// receive delivers the friend's packets until the relay connection ends. It
// returns true if the host's game is not there: a write can collect the error
// that pump would otherwise see.
func (b *bridge) receive(remote net.Conn, arrived func()) bool {
	buf := make([]byte, 65507)
	for {
		var header [3]byte
		if _, e := io.ReadFull(remote, header[:]); e != nil || int(header[0]) >= len(b.ports) || b.ports[header[0]] == nil {
			return false
		}
		n := int(binary.BigEndian.Uint16(header[1:]))
		if n > len(buf) {
			return false
		}
		if _, e := io.ReadFull(remote, buf[:n]); e != nil {
			return false
		}
		// A stopped world can release this UDP port to a passwordless game
		// before the next community poll. Recheck the exact local launch.
		if b.localReady != nil && !b.localReady() {
			return true
		}
		arrived()
		if b.seen != nil {
			b.seen(buf[:n])
		}
		p := b.ports[header[0]]
		if b.guest {
			p.mu.Lock()
			peer := p.peer
			p.mu.Unlock()
			if peer != nil {
				p.sock.WriteToUDP(buf[:n], peer)
			}
		} else if _, e := p.sock.Write(buf[:n]); e != nil {
			return true
		}
	}
}
