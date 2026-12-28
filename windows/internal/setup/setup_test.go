package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"gameharbor/windows/internal/preflight"
)

func TestWizardChecksTheBrowserAndSavesSettings(t *testing.T) {
	w, err := New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	folder := filepath.Join(t.TempDir(), "Game Harbor Host")
	network := preflight.Network{
		Name: "Home Ethernet", Address: netip.MustParseAddr("192.168.50.101"),
		Subnet: netip.MustParsePrefix("192.168.50.0/24"),
	}
	acceptNetwork := true
	w.inspect = func(_ context.Context) (preflight.Report, error) {
		return preflight.Report{DataDirectory: folder, JavaMajor: 21, JavaReady: true,
			Networks: []preflight.Network{network}}, nil
	}
	w.bind = func(n preflight.Network) (net.Listener, error) {
		if !acceptNetwork || n != network {
			return nil, errors.New("the chosen network changed")
		}
		return net.Listen("tcp4", "127.0.0.1:0")
	}
	done := make(chan error, 1)
	go func() { done <- w.Serve() }()
	t.Cleanup(func() {
		w.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	send := func(method, path string, input any, token, origin, host string, want int) []byte {
		t.Helper()
		var payload io.Reader
		if input != nil {
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			payload = bytes.NewReader(raw)
		}
		request, err := http.NewRequest(method, w.URL+path, payload)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("X-Harbor-Setup", token)
		request.Header.Set("Origin", origin)
		request.Header.Set("Content-Type", "application/json")
		if host != "" {
			request.Host = host
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != want {
			t.Fatalf("%s %s: %s %s", method, path, response.Status, raw)
		}
		return raw
	}
	send("GET", "/", nil, "", "", "", 200)
	send("GET", "/", nil, "", "", "different.example", 403)
	send("GET", "/setup/status", nil, "", "", "", 403)
	send("GET", "/minecraft/status", nil, "", "", "", 403)
	send("POST", "/minecraft/start", startOptions{Accept: true}, w.key, "http://different.example", "", 403)
	send("POST", "/minecraft/start", startOptions{Accept: false}, w.key, w.URL, "", 400)
	send("POST", "/minecraft/start", startOptions{Accept: true}, w.key, w.URL, "", 409)
	status := send("GET", "/minecraft/status", nil, w.key, "", "", 200)
	if !bytes.Contains(status, []byte(`"state":"stopped"`)) {
		t.Fatal("rejected request changed host state")
	}
	raw := send("GET", "/setup/status", nil, w.key, "", "", 200)
	if !bytes.Contains(raw, []byte("Home Ethernet")) {
		t.Fatal("network not listed")
	}
	post := func(v selection, want int) {
		send("POST", "/setup/save", v, w.key, w.URL, "", want)
	}
	input := selection{Name: "PC", Network: network, Trusted: true}
	send("POST", "/setup/save", input, w.key, "http://different.example", "", 403)
	post(selection{Name: "PC", Network: network}, 400)
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Fatal("inspection or rejected write created a folder")
	}
	post(input, 200)
	path := filepath.Join(folder, "settings.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved Settings
	if err := json.Unmarshal(original, &saved); err != nil || saved.Network != network || saved.Port == 0 {
		t.Fatalf("invalid setup %s, error %v", original, err)
	}
	acceptNetwork = false
	input.Name = "Other PC"
	post(input, 409)
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, original) {
		t.Fatalf("failed save changed settings: %v", err)
	}
	acceptNetwork = true
	post(input, 200)
	after, err = os.ReadFile(path)
	if err != nil || !bytes.Contains(after, []byte("Other PC")) {
		t.Fatalf("update failed: %v", err)
	}
}
