package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDesktopInvite(t *testing.T) {
	const uri = "gameharbor://boof.life/play/#v3/abcdefghijklmnopqrstuvwxyz.play.boof.life/1.21.1/234567abcdefghijklmnopqrst"
	const authority = "127.0.0.1:2222"
	const id = "0123456789abcdef0123456789abcdef"
	c := &companion{}
	h := c.handler(authority, "session")
	request := func(key, receipt string) (int, string) {
		req := httptest.NewRequest("POST", "http://"+authority+"/account", strings.NewReader(`{"Op":"takeDesktopInvite","ID":"`+receipt+`"}`))
		req.Header.Set("X-Harbor", key)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://"+authority)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var data map[string]string
		json.Unmarshal(w.Body.Bytes(), &data)
		return w.Code, data["Invite"]
	}
	offer := func(raw string) {
		c.follow(strings.NewReader(`{"DesktopInvite":"` + raw + `","Receipt":"` + id + `"}`))
	}
	offer(uri + "?x")
	if _, v := request("session", id); v != "" {
		t.Fatal("untrusted URL")
	}
	offer(uri)
	if c.fresh() {
		t.Fatal("invite refreshed stale worlds")
	}
	if code, _ := request("wrong", id); code != 403 {
		t.Fatal("unauthorized")
	}
	if _, v := request("session", "wrong"); v != "" {
		t.Fatal("ignored receipt")
	}
	if code, v := request("session", id); code != 200 || v != "https:"+strings.TrimPrefix(uri, "gameharbor:") {
		t.Fatal("missing invite")
	}
	if _, v := request("session", id); v != "" {
		t.Fatal("replay")
	}
	offer(uri)
	c.offerUntil = time.Now().Add(-1 * time.Second)
	if _, v := request("session", id); v != "" {
		t.Fatal("expired")
	}
}
