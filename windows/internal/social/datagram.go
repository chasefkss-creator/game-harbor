package social

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"sync"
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
		}
		if e != nil {
			return e
		}
		b.ports = append(b.ports, &gamePort{sock: sock})
	}
	return nil
}
func (b *bridge) forwardUDP(ctx context.Context, l login, id string, guest bool) {
	for ctx.Err() == nil {
		b.udpSession(ctx, l, id, guest)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
func (b *bridge) udpSession(ctx context.Context, l login, id string, guest bool) {
	remote, e := l.dial(ctx)
	if e != nil {
		return
	}
	stop := context.AfterFunc(ctx, func() { remote.Close() })
	defer stop()
	defer remote.Close()
	remote.SetDeadline(time.Now().Add(8 * time.Second))
	var ok bool
	if frame(remote, packet{l.Token, Request{Op: "stream", ID: id}}) != nil || read(remote, &ok, 20) != nil || !ok {
		return
	}
	remote.SetDeadline(time.Time{})
	var writers sync.WaitGroup
	var send sync.Mutex
	defer func() {
		remote.Close()
		for _, p := range b.ports {
			p.sock.SetReadDeadline(time.Now())
		}
		writers.Wait()
	}()
	for idx, p := range b.ports {
		p.sock.SetReadDeadline(time.Time{})
		writers.Go(func() {
			defer remote.Close()
			buf := make([]byte, 65510)
			buf[0] = byte(idx)
			for {
				n, peer, err := p.sock.ReadFromUDP(buf[3:])
				if err != nil {
					return
				}
				if guest {
					if !peer.IP.IsLoopback() {
						continue
					}
					p.mu.Lock()
					p.peer = peer
					p.mu.Unlock()
				}
				binary.BigEndian.PutUint16(buf[1:3], uint16(n))
				send.Lock()
				remote.SetWriteDeadline(time.Now().Add(8 * time.Second))
				_, err = remote.Write(buf[:n+3])
				send.Unlock()
				if err != nil {
					return
				}
			}
		})
	}
	buf := make([]byte, 65507)
	for {
		var header [3]byte
		if _, e = io.ReadFull(remote, header[:]); e != nil || int(header[0]) >= len(b.ports) {
			return
		}
		n := int(binary.BigEndian.Uint16(header[1:]))
		if n > len(buf) {
			return
		}
		if _, e = io.ReadFull(remote, buf[:n]); e != nil {
			return
		}
		p := b.ports[header[0]]
		if guest {
			p.mu.Lock()
			peer := p.peer
			p.mu.Unlock()
			if peer != nil {
				p.sock.WriteToUDP(buf[:n], peer)
			}
		} else {
			p.sock.Write(buf[:n])
		}
	}
}
