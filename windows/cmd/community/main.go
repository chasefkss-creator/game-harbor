// Standalone community service and Linux companion.
package main

import (
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"gameharbor/windows/internal/social"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"time"
)

func main() {
	dir := flag.String("data", "", "Private storage directory (defaults to the per-user config directory)")
	bind := flag.String("listen", "", "Start community service on this IPv4 address and port")
	addr := flag.String("advertise", "", "Public service IPv4 address and port, if different")
	codeFile := flag.String("code-file", "", "Save the private registration code here instead of printing it")
	public := flag.Bool("public", false, "Enable limited public signup with separate Linux service storage")
	also := flag.String("also", "", "Second IPv4 address and port for the public service, for example 0.0.0.0:443")
	gameBind := flag.String("minecraft-listen", "", "Optional public Minecraft Java TCP listener")
	domain := flag.String("minecraft-domain", "", "Wildcard DNS suffix for temporary Java addresses")
	first := flag.Int("guest-port-base", 0, "First of 32 private pilot guest ports, including TCP and UDP. The last serves the confirmation page (disabled by default)")
	flag.Parse()
	if *first != 0 && *gameBind == "" {
		log.Fatal("Guest ports require the Minecraft relay configuration")
	}
	if (*gameBind != "" || *domain != "") && (*bind == "" || *gameBind == "" || *domain == "") {
		log.Fatal("Use -listen, -minecraft-listen and -minecraft-domain together")
	}
	if *public {
		if *bind == "" || !filepath.IsAbs(*dir) {
			log.Fatal("-public requires -listen and a separate absolute -data directory")
		}
	}
	if *also != "" && !*public {
		log.Fatal("-also is only available with -public")
	}
	if *dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			log.Fatal(err)
		}
		*dir = filepath.Join(base, "game-harbor-community")
	}
	if err := os.MkdirAll(*dir, 0700); err != nil {
		log.Fatal(err)
	}
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt)
	if *bind != "" {
		start := social.Start
		if *public {
			start = func(root, bind, advertise string) (*social.Service, error) {
				return social.StartPublicAlso(root, bind, *also, advertise)
			}
		}
		if *gameBind != "" {
			start = func(root, bind, advertise string) (*social.Service, error) {
				return social.StartGuestService(root, bind, *also, advertise, *public, *gameBind, *domain, *first)
			}
		}
		service, e := start(*dir, *bind, *addr)
		if e != nil {
			log.Fatal(e)
		}
		defer service.Close()
		if *codeFile != "" {
			if e = os.WriteFile(*codeFile, []byte(service.Code+"\n"), 0600); e != nil {
				log.Fatal(e)
			}
		} else {
			fmt.Println(service.Code)
		}
		<-quit
		return
	}
	c := social.Client{Home: *dir}
	defer c.Close()
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		log.Fatal(e)
	}
	origin := "http://" + ln.Addr().String()
	key := rand.Text()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if "http://"+r.Host != origin {
			http.Error(w, "Invalid address", 403)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if r.URL.Path == "/" && r.Method == "GET" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, `<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><title>Game Harbor</title><body style="background:#11162b;max-width:850px;margin:4% auto"><h1 style="color:#c2abff;font:700 23px sans-serif">⚓ Game Harbor</h1><button hidden id="people"></button>`+social.Panel+`<script>document.getElementById("hostCommunity").hidden=true;document.getElementById("restartHost").hidden=true;
`+social.Script+`
startCommunity(async q=>{const r=await fetch('/account',{method:'POST',headers:{'X-Harbor':'`+key+`'},body:JSON.stringify(q)});if(!r.ok)throw Error(await r.text());return r.json()})</script></body>`)
			return
		}
		if r.URL.Path != "/account" || r.Method != "POST" || r.Header.Get("Origin") != origin || r.Header.Get("X-Harbor") != key {
			http.Error(w, "Use Game Harbor", 403)
			return
		}
		var q social.Request
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&q) != nil || q.Op == "host" {
			http.Error(w, "Invalid request", 400)
			return
		}
		data, e := c.Handle(q, nil)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(data)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()
	fmt.Println(origin)
	exec.Command("xdg-open", origin).Run()
	<-quit
}
