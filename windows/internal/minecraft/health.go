package minecraft

import (
	"bytes"
	"regexp"
	"time"
)

// Pointers distinguish unavailable counters from a measured zero.
type Health struct {
	Uptime   int64    `json:"uptime"`
	CPU      *int     `json:"cpu"`
	RAM      *uint64  `json:"ram"`
	Disk     *uint64  `json:"disk"`
	Budget   int      `json:"budget,omitempty"` // Planned RAM for this run, in GB.
	Warnings []string `json:"warnings,omitempty"`
}

type reading struct {
	at        time.Time
	cpu       *time.Duration
	ram, disk *uint64
}

func (r reading) health(start, lag time.Time, previous reading, ramGB int) *Health {
	h := &Health{Uptime: int64(r.at.Sub(start) / time.Second), RAM: r.ram, Disk: r.disk, Budget: ramGB}
	if previous.cpu != nil && r.cpu != nil && *r.cpu >= *previous.cpu && r.at.After(previous.at) {
		// 100% means one fully occupied core.
		value := int(float64(*r.cpu-*previous.cpu)*100/float64(r.at.Sub(previous.at)) + .5)
		h.CPU = &value
	}
	if r.disk != nil && *r.disk < 4<<30 {
		h.Warnings = append(h.Warnings, "Low disk space. Free space on the world drive for saves and backups.")
	}
	if r.ram != nil && ramGB > 0 && *r.ram >= uint64(ramGB)<<30 {
		h.Warnings = append(h.Warnings, "Java is using more than the planned RAM. Close unused apps and review server RAM.")
	}
	if !lag.IsZero() && r.at.Sub(lag) < time.Minute {
		h.Warnings = append(h.Warnings, "Minecraft fell behind in the last minute. If this repeats, lower simulation distance.")
	}
	return h
}

var lagLine = regexp.MustCompile(`^\[[\d:]+\] \[Server thread/WARN\](?: \[[^\]]+\])?: Can't keep up!`)

func crashHint(line []byte) string {
	if bytes.Contains(line, []byte("/INFO]")) || bytes.Contains(line, []byte("[CHAT]")) {
		return ""
	}
	for _, cause := range []struct{ marker, hint string }{
		{"There is not enough space on the disk", "Free space on the world drive before restarting."},
		{"java.lang.OutOfMemoryError", "Java ran out of memory. Close other apps and review the server RAM setting."},
		{"java.net.BindException", "Check the host network and close any other server using this port."},
		{"java.lang.UnsupportedClassVersionError", "Check the Java version required by the server and its mods."},
		{"Incompatible mods found", "Check the mod loader, mod versions and required dependencies."},
	} {
		if bytes.Contains(line, []byte(cause.marker)) {
			return " " + cause.hint
		}
	}
	return ""
}
