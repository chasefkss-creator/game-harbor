package main

import (
	"encoding/json"
	"fmt"
	"gameharbor/windows/internal/minecraft"
	webview "github.com/jchv/go-webview2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func TestGuestBrowser(t *testing.T) {
	if os.Getenv("GH_UI_TEST") != "1" {
		t.Skip()
	}
	if os.Getenv("GH_GUEST_DATA") == "" {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=^TestGuestBrowser$")
		cmd.Env = append(os.Environ(), "GH_GUEST_DATA="+dir)
		out, err := cmd.CombinedOutput()
		time.Sleep(1100 * time.Millisecond)
		if err != nil {
			t.Fatal(err, string(out))
		}
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	home := os.Getenv("GH_GUEST_DATA")
	a := &app{host: minecraft.New(), home: t.TempDir()}
	a.night.loaded = true
	a.night.Plans = []nightPlan{{ID: "plan", World: "test", Title: "Island", Guests: []nightGuest{{Name: "Alex", Invite: nightHash("once"), Until: time.Now().Add(time.Hour).Unix()}}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, guestHTML+"<script>"+storyJS+"</script>"+`<script>
 async function check(){
 const el=id=>document.getElementById(id)
 const until=async f=>{for(let n=0;n<120;n++){if(f())return;await new Promise(r=>setTimeout(r,30))}throw Error(el("notice").textContent+" · "+el("accountNote").textContent)}
 await until(()=>!document.querySelector("main").hidden)
 el("save").click()
 await until(()=>!el("saved").hidden)
 if(el("visible").checked)throw Error("Visibility default")
 el("star").click()
 await until(()=>el("star").textContent==="Remove favorite")
 el("move").click()
 await until(()=>/^\d{6}$/.test(el("moveCode").textContent))
 qaResult("ok")
 }
 window.addEventListener("load",()=>check().catch(e=>qaResult(String(e))))
 </script>`)
			return
		}
		var q nightInput
		if e := json.NewDecoder(r.Body).Decode(&q); e != nil {
			http.Error(w, "json", 400)
			return
		}
		a.gate.Lock()
		defer a.gate.Unlock()
		response, e := a.guest(q)
		if e != nil {
			response = map[string]string{"error": e.Error()}
		}
		json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()
	a.night.url = server.URL
	v := webview.NewWithOptions(webview.WebViewOptions{DataPath: home, WindowOptions: dashboardSize()})
	if v == nil {
		t.Fatal("webview")
	}
	defer v.Destroy()
	done := make(chan string, 1)
	finish := func(result string) {
		select {
		case done <- result:
			v.Dispatch(v.Terminate)
		default:
		}
	}
	if err := v.Bind("qaResult", finish); err != nil {
		t.Fatal(err)
	}
	timeout := time.AfterFunc(16*time.Second, func() { finish("timeout") })
	defer timeout.Stop()
	v.Navigate(server.URL + "/#once")
	v.Run()
	if result := <-done; result != "ok" {
		t.Fatal(result)
	}
}
