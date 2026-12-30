package social

import "golang.org/x/sys/windows"

func ownProcess(pid int) bool {
	mine, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer mine.Close()
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(proc)
	var token windows.Token
	if windows.OpenProcessToken(proc, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	user, err := mine.GetTokenUser()
	if err != nil {
		return false
	}
	owner, err := token.GetTokenUser()
	return err == nil && owner.User.Sid.Equals(user.User.Sid)
}
