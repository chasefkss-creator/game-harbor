// Command androidcommunity exposes only the local Android companion UI's JSON API.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"gameharbor/windows/internal/social"
)

const maxRequest = 16 << 10

// The Java side supplies the private storage directory separately from UI input.
type companion struct {
	mu     sync.Mutex
	client *social.Client
}

var phone companion

func main() {}

func (c *companion) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client != nil {
		c.client.Close()
		c.client = nil
	}
}

func failure(message string) []byte {
	b, _ := json.Marshal(map[string]string{"error": message})
	return b
}

// Deliberately omit Device, Active and Room. The social client's companion
// mode also checks the operation before accessing local files or the network.
type input struct {
	Op, Key, Name, Avatar, Minecraft, Target, Text, ID string
	Visible                                            bool
}

func (c *companion) exchange(home string, data []byte) []byte {
	if len(data) > maxRequest || !utf8.Valid(data) {
		return failure("Use a shorter, valid request.")
	}
	var in input
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || in.Op == "" {
		return failure("Invalid community request.")
	}
	q := social.Request{Op: in.Op, Key: in.Key, Name: in.Name, Avatar: in.Avatar, Minecraft: in.Minecraft, Target: in.Target, Text: in.Text, ID: in.ID, Visible: in.Visible}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || home == "/" || (c.client != nil && c.client.Home != home) {
		return failure("Invalid community storage.")
	}
	info, err := os.Lstat(home)
	if err != nil || !info.IsDir() {
		return failure("Private app storage unavailable.")
	}
	// Refuse indirect login files. social.Client creates a new file with mode 0600.
	login, err := os.Lstat(filepath.Join(home, "community-login.json"))
	if err == nil && (!login.Mode().IsRegular() || login.Size() > 4096) || err != nil && !os.IsNotExist(err) {
		return failure("Check your private community login.")
	}
	if c.client == nil {
		c.client = &social.Client{Home: home, Companion: true}
	}
	s, err := c.client.Handle(q, nil)
	if err != nil {
		var pathError *os.PathError
		if errors.As(err, &pathError) {
			return failure("Cannot update the private community login. Check device storage.")
		}
		if len(err.Error()) > 256 || strings.ContainsAny(err.Error(), "\r\n\x00") {
			return failure("Community request failed.")
		}
		return failure(err.Error())
	}
	// Keep local device credentials and internal routing IDs out of the UI.
	s.Token, s.Code = "", ""
	for n := range s.Invites {
		i := &s.Invites[n]
		i.Source, i.Recipient, i.Room.Session = "", "", ""
		if i.Room.Relay {
			i.Room.Address = ""
		}
	}
	b, err := json.Marshal(map[string]any{"result": s})
	if err != nil {
		return failure("Could not display the community.")
	}
	return b
}
