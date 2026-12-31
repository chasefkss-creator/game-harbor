package main

import (
	"context"
	webview2 "github.com/jchv/go-webview2"
	"syscall"
	"unsafe"
)

func dashboardSize() webview2.WindowOptions {
	user := syscall.NewLazyDLL("user32.dll")
	var work struct{ Left, Top, Right, Bottom int32 }
	ok, _, _ := user.NewProc("SystemParametersInfoW").Call(48, 0, uintptr(unsafe.Pointer(&work)), 0)
	width, height := uint(960), uint(640)
	if ok != 0 && work.Right > work.Left && work.Bottom > work.Top {
		width = min(1190, uint(work.Right-work.Left)*97/100)
		height = min(874, uint(work.Bottom-work.Top)*96/100)
	}
	return webview2.WindowOptions{Title: "Game Harbor", Width: width, Height: height, Center: true, IconId: 1}
}

// Leave the dashboard visible until Minecraft has finished saving.
func (a *app) protectClose(view webview2.WebView) error {
	controls := syscall.NewLazyDLL("comctl32.dll")
	next := controls.NewProc("DefSubclassProc")
	closing := false
	callback := syscall.NewCallback(func(hwnd, msg, wp, lp, id, data uintptr) uintptr {
		if msg == copyDataMessage {
			if link := receivedInvitation(lp); link != "" {
				a.desktopInvite.Store(&link)
				view.Dispatch(func() { view.Eval("window.dispatchEvent(new Event('harborInvite'))") })
				return 1
			}
			return 0
		}
		if msg == 0x10 {
			if dedicatedBusy() {
				a.window.Message("Game Harbor", "Save and stop your dedicated server before closing Game Harbor.", 0x40)
				return 0
			}
			if closing {
				return 0
			}
			state := a.host.Status().State
			if state != "stopped" && state != "failed" {
				if a.window.Message("Exit Game Harbor", "Save and stop Minecraft before closing Game Harbor?", 0x124) == 6 {
					closing = true
					a.host.Stop()
					go func() {
						a.host.Wait(context.Background())
						view.Dispatch(func() { closing = false; a.window.Close() })
					}()
				}
				return 0
			}
		}
		result, _, _ := next.Call(hwnd, msg, wp, lp)
		return result
	})
	ok, _, err := controls.NewProc("SetWindowSubclass").Call(a.window.Handle, callback, 1, 0)
	if ok == 0 {
		return err
	}
	prismUser.NewProc("SetPropW").Call(a.window.Handle, uintptr(unsafe.Pointer(inviteProperty)), inviteTag)
	return nil
}
