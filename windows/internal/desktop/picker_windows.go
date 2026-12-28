package desktop

import (
	"runtime"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// PickPack invokes the native file picker. No uploaded or remote paths.
func (w *Window) PickPack() string {
	type openFileName struct {
		Size                                 uint32
		Owner, Instance                      uintptr
		Filter, CustomFilter                 *uint16
		MaxCustomFilter, FilterIndex         uint32
		File                                 *uint16
		MaxFile                              uint32
		FileTitle                            *uint16
		MaxFileTitle                         uint32
		InitialDir, Title                    *uint16
		Flags                                uint32
		FileOffset, FileExtension            uint16
		DefaultExt                           *uint16
		CustomData, Hook, Template, Reserved uintptr
		Reserved2, FlagsEx                   uint32
	}
	filter := utf16.Encode([]rune("Modrinth packs (*.mrpack)\x00*.mrpack\x00\x00"))
	buf := make([]uint16, 32768)
	ofn := openFileName{Owner: w.Handle, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), Title: ptr("Choose a trusted Fabric modpack"), Flags: 0x80000 | 0x1000 | 0x800 | 8}
	ofn.Size = uint32(unsafe.Sizeof(ofn))
	ok, _, _ := syscall.NewLazyDLL("comdlg32.dll").NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&ofn)))
	runtime.KeepAlive(ofn)
	if ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
