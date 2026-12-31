package main

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"gameharbor/windows/internal/customsync"
)

func inherited(fd int) (net.Conn, error) {
	file := os.NewFile(uintptr(fd), "inherited")
	if file == nil {
		return nil, errors.New("Missing inherited connection.")
	}
	defer file.Close()
	return net.FileConn(file)
}

// curseKey asks the dashboard for its current key each time one is needed. The
// key is never an option, an environment variable or a file here. A failed or
// late answer closes the channel, so it cannot be mistaken for the next one.
func curseKey(conn net.Conn) func() string {
	var lock sync.Mutex
	return func() string {
		lock.Lock()
		defer lock.Unlock()
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		var size [2]byte
		_, err := conn.Write([]byte{'K'})
		if err == nil {
			_, err = io.ReadFull(conn, size[:])
		}
		n := binary.BigEndian.Uint16(size[:])
		if err != nil || n > 512 {
			conn.Close()
			return ""
		}
		key := make([]byte, n)
		if _, err := io.ReadFull(conn, key); err != nil {
			conn.Close()
			return ""
		}
		if !customsync.ValidCurseKey(string(key)) {
			return ""
		}
		return string(key)
	}
}
