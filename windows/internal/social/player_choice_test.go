package social

import (
	"context"
	"encoding/json"
	"gameharbor/windows/internal/launcher"
	"strings"
	"testing"
	"time"
)

func TestLocalPlayerSignInTimeout(t *testing.T) {
	c := Client{}
	defer c.Close()
	s := Screen{owner: "session-private", View: View{Me: Person{Name: "harbor"}}}
	sign := func(context.Context) (launcher.LinkProfile, error) {
		return launcher.LinkProfile{}, context.DeadlineExceeded
	}
	if err := c.choosePlayer(Request{Op: "reviewPlayer"}, &s, sign); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(c.choice.replies) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no reply")
		}
		time.Sleep(time.Millisecond)
	}
	v := c.choice.review(s.owner, time.Now())
	if v.Checking || v.Approval != "" || v.Note != "Microsoft sign-in timed out. Try again." {
		t.Fatalf("unhelpful timeout: %+v", v)
	}
	if err := c.choosePlayer(Request{Op: "reviewPlayer"}, &s, sign); err != nil {
		t.Fatal("cannot retry after a timeout", err)
	}
}

// A refused request must still end the previous account's sign-in and choice.
func TestLocalPlayerAccountSwitchRefused(t *testing.T) {
	for _, mode := range []string{"signed out", "launch running"} {
		t.Run(mode, func(t *testing.T) {
			c := Client{}
			defer c.Close()
			s := Screen{owner: "first", View: View{Me: Person{Name: "harbor"}}}
			stopped := make(chan struct{})
			sign := func(ctx context.Context) (launcher.LinkProfile, error) {
				<-ctx.Done()
				close(stopped)
				return launcher.LinkProfile{}, ctx.Err()
			}
			if err := c.choosePlayer(Request{Op: "reviewPlayer"}, &s, sign); err != nil {
				t.Fatal(err)
			}
			if mode == "signed out" {
				s = Screen{}
			} else {
				s.owner = "second"
				c.direct = &directJob{status: DirectStatus{State: "running"}}
			}
			if c.choosePlayer(Request{Op: "reviewPlayer"}, &s, sign) == nil {
				t.Fatal("request accepted")
			}
			if c.choice.active() || c.choice.owner != "" {
				t.Fatal("kept the previous account's sign-in")
			}
			select {
			case <-stopped:
			case <-time.After(2 * time.Second):
				t.Fatal("previous sign-in still running")
			}
		})
	}
}

func TestLocalPlayerReview(t *testing.T) {
	old := launcher.DirectPlay
	defer func() { launcher.DirectPlay = old }()
	launcher.DirectPlay = "test"
	if !launcher.Enabled() {
		t.Skip("desktop only")
	}
	const id = "1234567890abcdef1234567890abcdef"
	for _, mode := range []string{"confirm", "change device", "logout", "cancel", "expired", "late", "bad key"} {
		t.Run(mode, func(t *testing.T) {
			c := Client{}
			defer c.Close()
			s := Screen{owner: "session-private", View: View{Me: Person{Name: "harbor", Minecraft: "TypedName"}}}
			wait := make(chan struct{})
			sign := func(ctx context.Context) (launcher.LinkProfile, error) {
				select {
				case <-ctx.Done():
					return launcher.LinkProfile{}, ctx.Err()
				case <-wait:
				}
				return launcher.LinkProfile{Name: "JavaPlayer", UUID: id}, nil
			}
			action := func(op, key string) error {
				return c.choosePlayer(Request{Op: op, Key: key, Name: "FakeName"}, &s, sign)
			}
			if action("reviewPlayer", "") != nil || action("reviewPlayer", "") == nil {
				t.Fatal("single pending operation required")
			}
			if mode == "cancel" {
				if _, err := c.Handle(Request{Op: "clearPlayer"}, nil); err != nil {
					t.Fatal("cancel failed")
				}
				close(wait)
				if c.choice.review(s.owner, time.Now()).Candidate != "" {
					t.Fatal("late response")
				}
				return
			}
			close(wait)
			deadline := time.Now().Add(2 * time.Second)
			for len(c.choice.replies) == 0 {
				if time.Now().After(deadline) {
					t.Fatal("no reply")
				}
				time.Sleep(time.Millisecond)
			}
			now := time.Now()
			if mode == "late" {
				now = now.Add(2 * time.Minute)
			}
			v := c.choice.review(s.owner, now)
			if mode == "late" {
				if v.Approval != "" || v.Candidate != "" {
					t.Fatal("accepted old reply")
				}
				return
			}
			if v.Candidate != "JavaPlayer" || v.Approval == "" || v.Name != "" {
				t.Fatal("wrong candidate")
			}
			s.PlayerReview = v
			data, _ := json.Marshal(s)
			if strings.Contains(string(data), id) || strings.Contains(string(data), s.owner) {
				t.Fatal("private fields leaked")
			}
			key := v.Approval
			switch mode {
			case "change device":
				s.owner = "replacement"
			case "logout":
				c.stop()
			case "expired":
				c.choice.until = time.Now()
			case "bad key":
				key = "wrong"
			}
			if (action("confirmPlayer", key) == nil) != (mode == "confirm") {
				t.Fatal("confirmation mismatch")
			}
			if mode == "confirm" {
				if c.choice.player.UUID != id || s.Me.Minecraft != "TypedName" || action("confirmPlayer", key) == nil {
					t.Fatal("binding or replay")
				}
				if c.choice.review("other", time.Now()).Name != "" {
					t.Fatal("carried across devices")
				}
			}
		})
	}
}
