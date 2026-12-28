package minecraft

import (
	"bytes"
	"strings"
	"testing"
)

type consoleBuf struct{ bytes.Buffer }

func (b *consoleBuf) Close() error { return nil }
func TestOwnerControls(t *testing.T) {
	b := &consoleBuf{}
	h := New()
	h.current = &session{stdin: b}
	h.status.State = "running"
	for _, v := range []string{"day", "night", "clear", "rain", "save", "ticks", "players", "creative:Alex"} {
		if _, e := h.Control(v); e != nil {
			t.Fatal(e)
		}
	}
	for _, v := range []string{"op:@a", "rain\nstop", "kick:Alex\nstop", "op:Name WithSpace"} {
		if _, e := h.Control(v); e == nil {
			t.Fatal(v)
		}
	}
	if !strings.Contains(b.String(), "time set day\ntime set night\nweather clear\nweather rain\n") {
		t.Fatal(b.String())
	}
}
