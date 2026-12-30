package minecraft

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var processMemory = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

// PROCESS_MEMORY_COUNTERS, with SIZE_T fields matching the current architecture.
type memoryCounters struct {
	Size, Faults     uint32
	Peak, WorkingSet uintptr
	QuotaAndPaging   [6]uintptr
}

func processReading(handle windows.Handle, dir string) reading {
	r := reading{at: time.Now()}
	if handle != 0 {
		var created, exited, kernel, user windows.Filetime
		if windows.GetProcessTimes(handle, &created, &exited, &kernel, &user) == nil {
			ticks := func(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }
			cpu := time.Duration(ticks(kernel)+ticks(user)) * 100 * time.Nanosecond
			r.cpu = &cpu
		}
		var info memoryCounters
		info.Size = uint32(unsafe.Sizeof(info))
		if ok, _, _ := processMemory.Call(uintptr(handle), uintptr(unsafe.Pointer(&info)), uintptr(info.Size)); ok != 0 {
			ram := uint64(info.WorkingSet)
			r.ram = &ram
		}
	}
	var free uint64
	if path, err := windows.UTF16PtrFromString(dir); err == nil && windows.GetDiskFreeSpaceEx(path, &free, nil, nil) == nil {
		r.disk = &free
	}
	return r
}

func (h *Host) monitor(run *session, pid int, dir string, ramGB int) {
	// Capture a stable handle before Wait can release the process ID.
	handle, _ := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	start := time.Now()
	go func() {
		if handle != 0 {
			defer windows.CloseHandle(handle)
		}
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		var previous reading
		for {
			r := processReading(handle, dir)
			h.mu.Lock()
			if h.current != run || run.stopping {
				h.mu.Unlock()
				return
			}
			run.health = r.health(start, run.lag, previous, ramGB)
			h.mu.Unlock()
			previous = r
			select {
			case <-run.done:
				return
			case <-ticker.C:
			}
		}
	}()
}
