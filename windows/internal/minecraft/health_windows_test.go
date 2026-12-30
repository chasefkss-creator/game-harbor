package minecraft

import (
	"golang.org/x/sys/windows"
	"testing"
)

func TestLocalProcessReading(t *testing.T) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, windows.GetCurrentProcessId())
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	r := processReading(handle, t.TempDir())
	if r.cpu == nil || r.ram == nil || *r.ram == 0 || r.disk == nil {
		t.Fatalf("missing process counters %+v", r)
	}
}
