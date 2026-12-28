package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"gameharbor/windows/internal/minecraft"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const storyLog = `[20:00:00] [Server thread/INFO]: Starting minecraft server version 26.3
[20:00:10] [Server thread/INFO]: Done (8.123s)! For help, type "help"
[20:01:00] [Server thread/INFO]: Alex joined the game
[20:02:00] [Server thread/INFO]: Sam joined the game
[20:03:00] [Server thread/INFO]: <Alex> Fake joined the game
[20:04:00] [Server thread/INFO]: Alex has made the advancement [Stone Age]
[20:05:00] [Server thread/INFO]: Sam has made the advancement [Modded Secret]
[20:06:00] [Server thread/INFO]: Sam has made the advancement [visit evil.example]
[20:20:00] [Server thread/INFO]: Sam left the game
[20:30:10] [Server thread/INFO]: Stopping server
`

func storyApp(t *testing.T) (*app, minecraft.World) {
	t.Helper()
	a := &app{home: t.TempDir(), host: minecraft.New()}
	w, err := minecraft.CreateConfigured(a.home, "Test", minecraft.Vanilla("26.3"), minecraft.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	return a, w
}

func storyData(t *testing.T, q storyRequest) string {
	t.Helper()
	data, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func hostStory(t *testing.T, a *app, operation string, q storyRequest) storyScreen {
	t.Helper()
	v, err := a.story(operation, storyData(t, q))
	if err != nil {
		t.Fatal(operation, err)
	}
	return v.(storyScreen)
}

func friendStory(t *testing.T, a *app, world, guest, operation string, q storyRequest) storyScreen {
	t.Helper()
	v, err := a.guestStory(world, guest, operation, storyData(t, q))
	if err != nil {
		t.Fatal(operation, err)
	}
	return v.(storyScreen)
}

func TestStoryLog(t *testing.T) {
	end := time.Unix(1800000000, 0)
	s, found, err := readStoryLog(strings.NewReader(storyLog), end)
	if err != nil || !found {
		t.Fatal(found, err)
	}
	if s.Partial || s.Seconds != 1800 || s.Ended != end.Unix() || s.Started != end.Unix()-1800 || s.Peak != 2 || len(s.Players) != 2 || len(s.Milestones) != 2 {
		t.Fatalf("%+v", s)
	}
	unfinished := strings.Split(storyLog, "[20:20:00]")[0]
	if s, found, _ = readStoryLog(strings.NewReader(unfinished), end); !found || !s.Partial || s.Seconds != 0 || s.Ended != 0 {
		t.Fatalf("missing end: %+v", s)
	}
	if _, found, _ = readStoryLog(strings.NewReader("[20:00:00] [main/ERROR]: Failed to start\n"), end); found {
		t.Fatal("recorded a failed start")
	}
	long := strings.Replace(storyLog, "[20:01:00]", strings.Repeat("x", 200000)+"\n[20:01:00]", 1)
	if s, _, _ = readStoryLog(strings.NewReader(long), end); !s.Partial || len(s.Players) != 2 {
		t.Fatalf("long line: %+v", s)
	}
}

func TestStoryCapture(t *testing.T) {
	a, w := storyApp(t)
	logs := filepath.Join(w.Directory(a.home), "logs")
	if err := os.Mkdir(logs, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logs, "latest.log"), []byte(storyLog), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := a.captureStory(w); err != nil {
			t.Fatal(err)
		}
	}
	v := hostStory(t, a, "view", storyRequest{World: w.ID})
	if v.Story.Stats.Sessions != 1 || len(v.Story.Entries[0].Names) != 2 {
		t.Fatalf("%+v", v.Story)
	}
	v = hostStory(t, a, "view", storyRequest{World: w.ID, Preview: true})
	e := v.Story.Entries[0]
	if v.Owner || len(e.Names) != 0 || len(e.Milestones) != 1 || e.Milestones[0] != (storyAward{Title: "Stone Age"}) {
		t.Fatalf("preview leaked details: %+v", e)
	}
}

func TestStoryModeration(t *testing.T) {
	a, w := storyApp(t)
	hostStory(t, a, "add", storyRequest{World: w.ID, Caption: "Private note"})
	if _, err := a.guestStory(w.ID, "Sam", "view", "{}"); err == nil {
		t.Fatal("unshared story was visible")
	}
	hostStory(t, a, "sharing", storyRequest{World: w.ID, Allow: true})
	if v := friendStory(t, a, w.ID, "Sam", "view", storyRequest{}); len(v.Story.Entries) != 0 {
		t.Fatal("private note was visible")
	}
	v := friendStory(t, a, w.ID, "Sam", "add", storyRequest{Caption: "Our base", Share: true})
	if len(v.Story.Entries) != 1 || v.Story.Entries[0].Visibility != "pending" {
		t.Fatalf("%+v", v.Story)
	}
	id := v.Story.Entries[0].ID
	if v = friendStory(t, a, w.ID, "Alex", "view", storyRequest{}); len(v.Story.Entries) != 0 {
		t.Fatal("pending memory was visible to another guest")
	}
	for _, operation := range []string{"publish", "sharing"} {
		if _, err := a.guestStory(w.ID, "Sam", operation, storyData(t, storyRequest{ID: id, Allow: true})); err == nil {
			t.Fatal("guest could use", operation)
		}
	}
	if v = hostStory(t, a, "view", storyRequest{World: w.ID, Pending: true}); len(v.Story.Entries) != 1 {
		t.Fatal("missing review")
	}
	hostStory(t, a, "publish", storyRequest{World: w.ID, ID: id, Allow: true})
	if v = friendStory(t, a, w.ID, "Alex", "view", storyRequest{}); len(v.Story.Entries) != 1 {
		t.Fatal("approved memory was hidden")
	}
	if _, err := a.guestStory(w.ID, "Alex", "remove", storyData(t, storyRequest{ID: id})); err == nil {
		t.Fatal("guest removed another author's memory")
	}
	friendStory(t, a, w.ID, "Sam", "remove", storyRequest{ID: id})
	for range storyMaxPending {
		friendStory(t, a, w.ID, "Sam", "add", storyRequest{Caption: "Note"})
	}
	if _, err := a.guestStory(w.ID, "Sam", "add", storyData(t, storyRequest{Caption: "Extra"})); err == nil {
		t.Fatal("pending limit was ignored")
	}
	hostStory(t, a, "sharing", storyRequest{World: w.ID})
	if _, err := a.guestStory(w.ID, "Sam", "view", "{}"); err == nil {
		t.Fatal("sharing stayed on")
	}
}

func TestStoryPhoto(t *testing.T) {
	encode := func(width int) []byte {
		var out bytes.Buffer
		if err := png.Encode(&out, image.NewNRGBA(image.Rect(0, 0, width, 2))); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	url := func(data []byte) string { return storyPNG + base64.StdEncoding.EncodeToString(data) }
	clean, err := cleanStoryPhoto(url(append(encode(3), "private trailer"...)))
	if err != nil || bytes.Contains(clean, []byte("private trailer")) {
		t.Fatal("trailing data survived", err)
	}
	for _, bad := range []string{"", "data:image/jpeg;base64,AAAA", storyPNG + "AAAA", url(encode(storyMaxSide + 1))} {
		if _, err := cleanStoryPhoto(bad); err == nil {
			t.Fatal("accepted an invalid photo")
		}
	}
}

func TestStoryDamagedRecordPreserved(t *testing.T) {
	a, w := storyApp(t)
	hostStory(t, a, "add", storyRequest{World: w.ID, Caption: "Note"})
	path := filepath.Join(w.Directory(a.home), "harbor-story", "story.json")
	if err := os.WriteFile(path, []byte("{damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.story("add", storyData(t, storyRequest{World: w.ID, Caption: "New"})); err == nil {
		t.Fatal("damaged story was accepted")
	}
	if data, _ := os.ReadFile(path); string(data) != "{damaged" {
		t.Fatal("damaged story was overwritten")
	}
}
