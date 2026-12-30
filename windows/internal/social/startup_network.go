package social

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// startupPrivate is a saved remote community other than the built-in one.
const startupPrivate = "private"

var errSavedLogin = errors.New("Unable to read the community login.")

// activeLogin reads the active login without changing anything. No file means
// nobody signed in. Damaged data is an error, never a reason to go online.
func activeLogin(home string) (l login, found bool, _ error) {
	name := "community-login.json"
	if exists(filepath.Join(home, "community-use-online.json")) {
		name = "community-online.json"
	}
	file := filepath.Join(home, name)
	info, e := os.Stat(file)
	if os.IsNotExist(e) {
		return login{}, false, nil
	}
	if e != nil || !info.Mode().IsRegular() {
		return login{}, false, errSavedLogin
	}
	f, e := os.Open(file)
	if e != nil {
		return login{}, false, errSavedLogin
	}
	defer f.Close()
	const most = 8192
	data, e := io.ReadAll(io.LimitReader(f, most+1))
	if e != nil || len(data) > most || json.Unmarshal(data, &l) != nil || l.Token == "" {
		return login{}, false, errSavedLogin
	}
	// Check the destination like a pasted code. The token has its own rules.
	if _, e = parse("GH7/" + l.Address + "/" + l.Pin + "/" + strings.Repeat("x", 20)); e != nil {
		return login{}, false, errSavedLogin
	}
	return l, true, nil
}

// StartupNetwork picks a working route to the built-in service when the app
// opens. A saved home or private community is the player's own choice, so it is
// only reported: nothing is contacted. Accounts and settings never change.
func StartupNetwork(home string) (Screen, error) {
	var s Screen
	l, found, e := activeLogin(home)
	if e != nil {
		return s, e
	}
	r := online.Load()
	if found && !r.serves(l) {
		s.Connection = startupPrivate
		if homeCode(l.Address) {
			s.Connection = testHome
		}
		return s, nil
	}
	s.Public = true
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	conn, route := r.probe(ctx)
	if conn == nil {
		r.forget()
		s.Connection = route
		return s, nil
	}
	defer conn.Close()
	// Later calls start with the port that worked. A broken exchange forgets it.
	if route == testBackup {
		r.worked(r.backup)
	} else {
		r.worked(r.address)
	}
	s.Connection = route
	if !found {
		if route == testOK {
			s.Connection = testSignedOut
		}
		return s, nil
	}
	v, e := l.exchange(ctx, conn, Request{Op: "capacity"})
	switch {
	case e != nil && e.Error() == expired.Error():
		s.Connection = testSignedOut
	case e != nil:
		s.Connection = testUnknown
	case v.Capacity == linkBusy || v.Capacity == linkMonth:
		s.Connection = v.Capacity
	case v.Capacity != "ok":
		s.Connection = testUnknown
	}
	return s, nil
}
