package customsync

import (
	"os"
	"runtime"
	"syscall"
)

const scanOpenFlags = 0

func scanReparse(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || st.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func scanSingle(root *os.Root, name string, info os.FileInfo) bool {
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	var data syscall.ByHandleFileInformation
	err = syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &data)
	runtime.KeepAlive(f)
	st, e := f.Stat()
	return err == nil && e == nil && data.NumberOfLinks == 1 && scanSame(info, st)
}
