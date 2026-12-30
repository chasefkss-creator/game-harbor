package social

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"
	"unicode/utf8"
)

type lanVersion struct {
	Name     string
	Protocol int
}

var errLANAuth = errors.New("Could not confirm Minecraft sign-in. Offline or unverified worlds cannot be shared.")

func lanField(b []byte) []byte {
	return append(binary.AppendUvarint(nil, uint64(len(b))), b...)
}

type lanReader interface {
	io.Reader
	io.ByteReader
}

func lanReadField(r lanReader, maxSize int) ([]byte, error) {
	n, e := binary.ReadUvarint(r)
	if e != nil || n > uint64(maxSize) {
		return nil, errLANAuth
	}
	b := make([]byte, int(n))
	_, e = io.ReadFull(r, b)
	return b, e
}

// Read just the first response. Never submit credentials or complete a login.
func lanExchange(ctx context.Context, target netip.AddrPort, protocol int, state byte, packet []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", target.String())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	hello := binary.AppendUvarint([]byte{0}, uint64(protocol))
	hello = append(hello, lanField([]byte(target.Addr().String()))...)
	hello = binary.BigEndian.AppendUint16(hello, target.Port())
	hello = append(hello, state)
	if _, err = conn.Write(append(lanField(hello), lanField(packet)...)); err != nil {
		return nil, err
	}
	return lanReadField(bufio.NewReader(conn), 128<<10)
}

func lanStatus(ctx context.Context, target netip.AddrPort) (lanVersion, bool) {
	raw, err := lanExchange(ctx, target, 754, 1, []byte{0})
	if err != nil || len(raw) < 2 || raw[0] != 0 {
		return lanVersion{}, false
	}
	r := bytes.NewReader(raw[1:])
	b, e := lanReadField(r, 32767*3)
	var status struct {
		Version     lanVersion
		Players     *struct{ Online, Max int }
		Description json.RawMessage
	}
	if e != nil || r.Len() != 0 || !utf8.Valid(b) || json.Unmarshal(b, &status) != nil {
		return lanVersion{}, false
	}
	v := status.Version
	return v, v.Protocol >= 47 && v.Protocol <= 65535 && valid(v.Name, 24) && len(v.Name) <= 24 &&
		(status.Players != nil || len(status.Description) > 0)
}

func lanLoginStart(protocol int) []byte {
	name := "Harbor" + rand.Text()[:8]
	b := append([]byte{0}, lanField([]byte(name))...)
	// 1.19–1.19.2 had an optional signature. 1.19.1 added an optional
	// profile ID, required since 1.20.2.
	if protocol == 759 || protocol == 760 {
		b = append(b, 0)
	}
	if protocol >= 760 && protocol < 764 {
		b = append(b, 0)
	}
	if protocol >= 764 {
		var uuid [16]byte
		rand.Read(uuid[:])
		uuid[6] = uuid[6]&15 | 64
		uuid[8] = uuid[8]&63 | 128
		b = append(b, uuid[:]...)
	}
	return b
}

// Login Success, compression, disconnects, plugin negotiation and malformed
// packets are all inconclusive. Since 1.20.5 encryption alone is insufficient.
func lanRequiresLogin(raw []byte, protocol int) bool {
	if len(raw) < 2 || raw[0] != 1 {
		return false
	}
	r := bytes.NewReader(raw[1:])
	id, e := lanReadField(r, 20)
	if e != nil || !utf8.Valid(id) {
		return false
	}
	key, e := lanReadField(r, 4096)
	if e != nil {
		return false
	}
	public, e := x509.ParsePKIXPublicKey(key)
	if _, ok := public.(*rsa.PublicKey); e != nil || !ok {
		return false
	}
	token, e := lanReadField(r, 256)
	if e != nil || len(token) == 0 {
		return false
	}
	if protocol >= 766 {
		auth, e := r.ReadByte()
		if e != nil || auth != 1 {
			return false
		}
	}
	return r.Len() == 0
}
