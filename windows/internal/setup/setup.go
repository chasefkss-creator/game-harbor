// Package setup serves the per-user Windows host setup over loopback.
package setup

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"gameharbor/windows/internal/preflight"
)

//go:embed wizard.html
var page []byte

type Settings struct {
	Format  int               `json:"format"`
	Name    string            `json:"name"`
	Network preflight.Network `json:"network"`
	Port    int               `json:"port"`
}

type selection struct {
	Name    string            `json:"name"`
	Network preflight.Network `json:"network"`
	Trusted bool              `json:"trusted"`
}

type Wizard struct {
	URL     string
	server  *http.Server
	local   net.Listener
	key     string
	inspect func(context.Context) (preflight.Report, error)
	bind    func(preflight.Network) (net.Listener, error)
	mu      sync.Mutex
}

func New() (*Wizard, error) {
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		local.Close()
		return nil, err
	}
	w := &Wizard{
		URL: "http://" + local.Addr().String(), local: local, key: hex.EncodeToString(key),
		inspect: preflight.Inspect, bind: preflight.GuestListener,
	}
	w.server = &http.Server{
		Handler: w, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8 * 1024,
	}
	return w, nil
}

func (w *Wizard) StartURL() string {
	return w.URL + "/#" + w.key
}

func (w *Wizard) Serve() error {
	err := w.server.Serve(w.local)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (w *Wizard) Close() error {
	defer w.local.Close()
	return w.server.Close()
}

func writeJSON(out http.ResponseWriter, status int, body any) {
	out.Header().Set("Content-Type", "application/json; charset=utf-8")
	out.WriteHeader(status)
	_ = json.NewEncoder(out).Encode(body)
}

func problem(out http.ResponseWriter, status int, message string) {
	writeJSON(out, status, map[string]string{"error": message})
}

func (w *Wizard) ServeHTTP(out http.ResponseWriter, request *http.Request) {
	out.Header().Set("Cache-Control", "no-store")
	out.Header().Set("Referrer-Policy", "no-referrer")
	out.Header().Set("X-Content-Type-Options", "nosniff")
	out.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if request.Host != w.local.Addr().String() {
		problem(out, http.StatusForbidden, "Open the setup link from Game Harbor.")
		return
	}
	if request.Method == http.MethodGet && request.URL.Path == "/" {
		out.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = out.Write(page)
		return
	}
	if subtle.ConstantTimeCompare([]byte(request.Header.Get("X-Harbor-Setup")), []byte(w.key)) != 1 {
		problem(out, http.StatusForbidden, "Open the private setup link again.")
		return
	}
	switch {
	case request.Method == http.MethodGet && request.URL.Path == "/setup/status":
		report, err := w.inspect(request.Context())
		if err != nil {
			problem(out, http.StatusServiceUnavailable, "Couldn’t inspect your PC. Check your network and reopen setup.")
			return
		}
		writeJSON(out, http.StatusOK, report)
	case request.Method == http.MethodPost && request.URL.Path == "/setup/save":
		w.save(out, request)
	default:
		problem(out, http.StatusNotFound, "Setup action not found.")
	}
}

func (w *Wizard) save(out http.ResponseWriter, request *http.Request) {
	media, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || request.Header.Get("Origin") != w.URL {
		problem(out, http.StatusForbidden, "Submit settings from the local wizard.")
		return
	}
	var input selection
	decoder := json.NewDecoder(http.MaxBytesReader(out, request.Body, 4096))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		problem(out, http.StatusBadRequest, "Choose a name and home network.")
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	nameLength := len([]rune(input.Name))
	if nameLength == 0 || nameLength > 40 || strings.IndexFunc(input.Name, func(r rune) bool {
		return !unicode.IsPrint(r) || (!unicode.IsLetter(r) && !unicode.IsNumber(r) &&
			!strings.ContainsRune(" -_.'’", r))
	}) >= 0 {
		problem(out, http.StatusBadRequest, "Use 1–40 letters, numbers, spaces or simple punctuation for the PC name.")
		return
	}
	if !input.Trusted {
		problem(out, http.StatusBadRequest, "Confirm that you trust this home network.")
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	report, err := w.inspect(request.Context())
	if err != nil {
		problem(out, http.StatusServiceUnavailable, "Couldn’t check this PC. Try again.")
		return
	}
	listener, err := w.bind(input.Network)
	if err != nil {
		problem(out, http.StatusConflict, err.Error())
		return
	}
	defer listener.Close()
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		problem(out, http.StatusServiceUnavailable, "Couldn’t check the home network port.")
		return
	}
	settings := Settings{Format: 1, Name: input.Name, Network: input.Network, Port: address.Port}
	if err := store(report.DataDirectory, settings); err != nil {
		problem(out, http.StatusInternalServerError, "Couldn’t save settings in your Windows app data folder.")
		return
	}
	writeJSON(out, http.StatusOK, settings)
}

// store stages the entire document in the destination directory before
// replacing the prior settings. A failed write leaves the old file readable.
func store(folder string, settings Settings) error {
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(folder, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(settings)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), filepath.Join(folder, "settings.json"))
}
