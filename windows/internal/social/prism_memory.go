package social

import (
	"fmt"
	"strconv"
)

// PrismMemory is the entire launcher preference allowed on an updated copy.
// Always rebuild it from bounded integers, never copy JVM arguments or commands.
type PrismMemory struct {
	Minimum int `json:"minimum"`
	Maximum int `json:"maximum"`
}

func ReviewMemory(fields map[string]string) *PrismMemory {
	if fields["OverrideMemory"] != "true" {
		return nil
	}
	read := func(key string) int {
		if len(fields[key]) > 5 || !defaultPackField(key, fields[key]) {
			return 0
		}
		n, _ := strconv.Atoi(fields[key])
		return n
	}
	lo, hi := read("MinMemAlloc"), read("MaxMemAlloc")
	if lo < 256 || hi < 1024 || lo > hi || hi > 16384 {
		return nil
	}
	return &PrismMemory{lo, hi}
}

func (m PrismMemory) Settings() string {
	return fmt.Sprintf("OverrideMemory=true\nMinMemAlloc=%d\nMaxMemAlloc=%d\n", m.Minimum, m.Maximum)
}
