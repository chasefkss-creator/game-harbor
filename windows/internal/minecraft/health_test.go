package minecraft

import (
	"strings"
	"testing"
	"time"
)

func TestHealthCounters(t *testing.T) {
	start := time.Unix(500, 0)
	previous := reading{at: start}
	first := previous.health(start, time.Time{}, reading{}, 4)
	if first.CPU != nil || first.Disk != nil || first.RAM != nil || len(first.Warnings) != 0 {
		t.Fatalf("missing metrics %+v", first)
	}
	before, after := time.Second, 7*time.Second
	ram, disk := uint64(5<<30), uint64(0)
	previous.cpu = &before
	current := reading{start.Add(5 * time.Second), &after, &ram, &disk}
	h := current.health(start, start, previous, 4)
	if h.Uptime != 5 || *h.CPU != 120 || h.Budget != 4 || len(h.Warnings) != 3 {
		t.Fatalf("pressure %+v", h)
	}
	current.at = start.Add(time.Minute)
	ram, disk = 2<<30, 4<<30
	if h := current.health(start, start, previous, 4); len(h.Warnings) != 0 {
		t.Fatalf("stale warnings %+v", h)
	}
}

func TestHealthOutput(t *testing.T) {
	count := 0
	lines := serverOutput{lag: func() { count++ }}
	lines.Write([]byte("[12:00:01] [Server thread/INFO]: <Alex> [Server thread/WARN]: Can't keep up! java.lang.OutOfMemoryError\n"))
	if count != 0 || lines.hint != "" {
		t.Fatal("chat changed health")
	}
	lines.Write([]byte("[12:00:00] [Server thread/WARN]: Can't keep "))
	lines.Write([]byte("up! Is the server overloaded?\njava.lang.OutOfMemoryError: private data\n"))
	if count != 1 || !strings.Contains(lines.hint, "RAM") || strings.Contains(lines.hint, "private") {
		t.Fatal(count, lines.hint)
	}
}
