// Package desktop implements the two local Windows interfaces. No browser,
// local HTTP server, console, elevated permissions or runtime installer.
package desktop

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	user          = syscall.NewLazyDLL("user32.dll")
	gdi           = syscall.NewLazyDLL("gdi32.dll")
	shell         = syscall.NewLazyDLL("shell32.dll")
	kernel        = syscall.NewLazyDLL("kernel32.dll")
	create        = user.NewProc("CreateWindowExW")
	send          = user.NewProc("SendMessageW")
	post          = user.NewProc("PostMessageW")
	setText       = user.NewProc("SetWindowTextW")
	getText       = user.NewProc("GetWindowTextW")
	enable        = user.NewProc("EnableWindow")
	focus         = user.NewProc("SetFocus")
	destroy       = user.NewProc("DestroyWindow")
	defProc       = user.NewProc("DefWindowProcW")
	setColor      = gdi.NewProc("SetTextColor")
	setBackground = gdi.NewProc("SetBkColor")
	setMode       = gdi.NewProc("SetBkMode")
	fill          = user.NewProc("FillRect")
	draw          = user.NewProc("DrawTextW")
)

const (
	navy    = 0x392218
	dark    = 0x402817
	muted   = 0x735748
	teal    = 0x716100
	white   = 0xffffff
	pale    = 0xf9f4ee
	green   = 0xcfeec0
	wmClose = 0x10
	width   = 708
	height  = 590
)

type class struct {
	size, style                        uint32
	handler                            uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menuName, className                *uint16
	iconSmall                          uintptr
}
type event struct {
	window         uintptr
	id             uint32
	wParam, lParam uintptr
	time           uint32
	x, y           int32
	private        uint32
}
type rect struct{ left, top, right, bottom int32 }
type drawItem struct {
	kind, id, item, action, state uint32
	control, dc                   uintptr
	area                          rect
	data                          uintptr
}

type Window struct {
	Handle, instance           uintptr
	normal, bold, title, small uintptr
	brushes                    map[uintptr]uintptr
	controls                   []uintptr
	actions                    map[uintptr]func()
	colors                     map[uintptr][2]uintptr
	buttons                    map[uintptr]bool
	Tick                       func()
	BeforeClose                func() bool
}

func ptr(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		p, _ = syscall.UTF16PtrFromString("")
	}
	return p
}
func font(size int32, weight uintptr) uintptr {
	face := ptr("Segoe UI")
	f, _, _ := gdi.NewProc("CreateFontW").Call(uintptr(-size), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	runtime.KeepAlive(face)
	return f
}
func (w *Window) brush(color uintptr) uintptr {
	if w.brushes[color] == 0 {
		w.brushes[color], _, _ = gdi.NewProc("CreateSolidBrush").Call(color)
	}
	return w.brushes[color]
}
func (w *Window) Message(title, body string, flags uintptr) uintptr {
	t, b := ptr(title), ptr(body)
	result, _, _ := user.NewProc("MessageBoxW").Call(w.Handle, uintptr(unsafe.Pointer(b)), uintptr(unsafe.Pointer(t)), flags)
	runtime.KeepAlive(t)
	runtime.KeepAlive(b)
	return result
}
func (w *Window) Error(err error) { w.Message("Game Harbor", err.Error(), 0x30) }
func (w *Window) Open(target string) bool {
	action, path := ptr("open"), ptr(target)
	r, _, _ := shell.NewProc("ShellExecuteW").Call(w.Handle, uintptr(unsafe.Pointer(action)), uintptr(unsafe.Pointer(path)), 0, 0, 1)
	runtime.KeepAlive(action)
	runtime.KeepAlive(path)
	return r > 32
}
func (w *Window) Close() { post.Call(w.Handle, wmClose, 0, 0) }
func (w *Window) child(kind, text string, x, y, dx, dy, style, ex, f uintptr) uintptr {
	id := uintptr(len(w.controls) + 100)
	k, v := ptr(kind), ptr(text)
	h, _, e := create.Call(ex, uintptr(unsafe.Pointer(k)), uintptr(unsafe.Pointer(v)), 0x50000000|style, x, y, dx, dy, w.Handle, id, w.instance, 0)
	runtime.KeepAlive(k)
	runtime.KeepAlive(v)
	if h == 0 {
		panic(fmt.Sprintf("Windows could not create a %s control (%v)", kind, e))
	}
	w.controls = append(w.controls, h)
	send.Call(h, 0x30, f, 1)
	return h
}
func (w *Window) label(text string, x, y, dx, dy, f, fg, bg uintptr) uintptr {
	h := w.child("STATIC", text, x, y, dx, dy, 0x80, 0, f)
	w.colors[h] = [2]uintptr{fg, bg}
	user.NewProc("InvalidateRect").Call(h, 0, 1)
	return h
}
func (w *Window) Text(s string, x, y, dx, dy uintptr) uintptr {
	return w.label(s, x, y, dx, dy, w.normal, muted, white)
}
func (w *Window) Label(s string, x, y, dx uintptr) uintptr {
	return w.label(s, x, y, dx, 25, w.bold, dark, white)
}
func (w *Window) Note(s string, y, dy uintptr) uintptr {
	return w.label(s, 36, y, 636, dy, w.small, muted, white)
}
func (w *Window) Edit(s string, x, y, dx, limit uintptr) uintptr {
	h := w.child("EDIT", s, x, y, dx, 30, 0x10080, 0x200, w.normal)
	send.Call(h, 0xc5, limit, 0)
	send.Call(h, 0xd3, 3, 6+(6<<16))
	return h
}
func (w *Window) Check(s string, x, y, dx uintptr) uintptr {
	h := w.child("BUTTON", s, x, y, dx, 30, 0x10003, 0, w.normal)
	w.colors[h] = [2]uintptr{dark, white}
	user.NewProc("InvalidateRect").Call(h, 0, 1)
	return h
}
func Checked(h uintptr) bool { r, _, _ := send.Call(h, 0xf0, 0, 0); return r == 1 }
func Mark(h uintptr, on bool) {
	var b uintptr
	if on {
		b = 1
	}
	send.Call(h, 0xf1, b, 0)
}
func (w *Window) Button(s string, x, y, dx uintptr, primary bool, action func()) uintptr {
	h := w.child("BUTTON", s, x, y, dx, 42, 0x1000b, 0, w.bold)
	w.actions[h] = action
	w.buttons[h] = primary
	user.NewProc("InvalidateRect").Call(h, 0, 1)
	return h
}
func (w *Window) Combo(items []string, index int, x, y, dx uintptr) uintptr {
	h := w.child("COMBOBOX", "", x, y, dx, 270, 0x210003, 0, w.normal)
	send.Call(h, 0x153, ^uintptr(0), 26)
	for _, s := range items {
		Add(h, s)
	}
	Select(h, index)
	return h
}
func Add(h uintptr, s string) {
	text := ptr(s)
	send.Call(h, 0x143, 0, uintptr(unsafe.Pointer(text)))
	runtime.KeepAlive(text)
}
func Index(h uintptr) int                         { i, _, _ := send.Call(h, 0x147, 0, 0); return int(int32(i)) }
func Select(h uintptr, i int)                     { send.Call(h, 0x14e, uintptr(i), 0) }
func (w *Window) Change(h uintptr, action func()) { w.actions[h] = action }
func Set(h uintptr, text string) {
	if Read(h) == text {
		return
	}
	v := ptr(text)
	setText.Call(h, uintptr(unsafe.Pointer(v)))
	runtime.KeepAlive(v)
}
func Read(h uintptr) string {
	var b [2048]uint16
	getText.Call(h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return syscall.UTF16ToString(b[:])
}
func Enable(h uintptr, on bool) {
	var b uintptr
	if on {
		b = 1
	}
	enable.Call(h, b)
}
func Focus(h uintptr) { focus.Call(h) }
func (w *Window) Page(section, title, subtitle string) {
	w.Tick = nil
	w.actions = map[uintptr]func(){}
	w.buttons = map[uintptr]bool{}
	w.colors = map[uintptr][2]uintptr{}
	for _, h := range w.controls {
		destroy.Call(h)
	}
	w.controls = nil
	w.label("", 0, 0, width, 20, w.bold, white, navy)
	w.label("", 0, 20, 36, 29, w.bold, white, navy)
	w.label("GAME  HARBOR", 36, 20, 402, 29, w.bold, green, navy)
	w.label(section, 438, 20, width-438, 29, w.small, white, navy)
	w.label("", 0, 49, width, 15, w.bold, white, navy)
	if r := []rune(title); len(r) > 32 {
		title = string(r[:31]) + "…"
	}
	w.label(title, 36, 87, 640, 44, w.title, dark, white)
	w.Text(subtitle, 36, 133, 636, 44)
}

func (w *Window) drawButton(d *drawItem) {
	bg, fg := uintptr(pale), uintptr(dark)
	if w.buttons[d.control] {
		bg, fg = teal, white
	}
	if d.state&1 != 0 {
		bg, fg = navy, white
	}
	if d.state&4 != 0 {
		bg, fg = 0xf7f5f3, 0x9c928c
	}
	fill.Call(d.dc, uintptr(unsafe.Pointer(&d.area)), w.brush(bg))
	setColor.Call(d.dc, fg)
	setMode.Call(d.dc, 1)
	old, _, _ := gdi.NewProc("SelectObject").Call(d.dc, w.bold)
	s := ptr(Read(d.control))
	draw.Call(d.dc, uintptr(unsafe.Pointer(s)), ^uintptr(0), uintptr(unsafe.Pointer(&d.area)), 0x25)
	runtime.KeepAlive(s)
	gdi.NewProc("SelectObject").Call(d.dc, old)
	if d.state&16 != 0 {
		user.NewProc("DrawFocusRect").Call(d.dc, uintptr(unsafe.Pointer(&d.area)))
	}
}

func Run(title string, init func(*Window)) {
	runtime.LockOSThread()
	w := &Window{brushes: map[uintptr]uintptr{}, normal: font(17, 400), bold: font(17, 650), title: font(32, 700), small: font(15, 400)}
	defer func() {
		if e := recover(); e != nil {
			w.Message("Game Harbor", fmt.Sprint(e), 0x10)
		}
	}()
	w.instance, _, _ = kernel.NewProc("GetModuleHandleW").Call(0)
	icon, _, _ := user.NewProc("LoadIconW").Call(w.instance, 1)
	if icon == 0 {
		icon, _, _ = user.NewProc("LoadIconW").Call(0, 32512)
	}
	cursor, _, _ := user.NewProc("LoadCursorW").Call(0, 32512)
	name := ptr("GameHarborDesktop")
	// LPARAM also carries integers. Only WM_DRAWITEM contains a DRAWITEMSTRUCT.
	proc := syscall.NewCallback(func(hwnd uintptr, id uint32, wp uintptr, lp uintptr) uintptr {
		switch id {
		case 0x111:
			code := wp >> 16
			if f := w.actions[lp]; f != nil && (code == 0 || code == 1 || code == 0x300) {
				f()
			}
			return 0
		case 0x113:
			if w.Tick != nil {
				w.Tick()
			}
			return 0
		case 0x135, 0x138:
			if c, ok := w.colors[lp]; ok {
				setColor.Call(wp, c[0])
				setBackground.Call(wp, c[1])
				return w.brush(c[1])
			}
		case 0x2b:
			if lp != 0 {
				var d drawItem
				kernel.NewProc("RtlMoveMemory").Call(uintptr(unsafe.Pointer(&d)), lp, unsafe.Sizeof(d))
				if d.kind == 4 {
					w.drawButton(&d)
					return 1
				}
			}
		case wmClose:
			if w.BeforeClose == nil || w.BeforeClose() {
				destroy.Call(hwnd)
			}
			return 0
		case 2:
			user.NewProc("PostQuitMessage").Call(0)
			return 0
		}
		v, _, _ := defProc.Call(hwnd, uintptr(id), wp, lp)
		return v
	})
	cls := class{handler: proc, instance: w.instance, icon: icon, iconSmall: icon, cursor: cursor, background: w.brush(white), className: name}
	cls.size = uint32(unsafe.Sizeof(cls))
	if r, _, e := user.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&cls))); r == 0 {
		w.Error(e)
		return
	}
	caption := ptr(title)
	style := uintptr(0x02ca0000)
	size := rect{right: width, bottom: height}
	user.NewProc("AdjustWindowRect").Call(uintptr(unsafe.Pointer(&size)), style, 0)
	dx, dy := uintptr(size.right-size.left), uintptr(size.bottom-size.top)
	sw, _, _ := user.NewProc("GetSystemMetrics").Call(0)
	sh, _, _ := user.NewProc("GetSystemMetrics").Call(1)
	var e error
	w.Handle, _, e = create.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(caption)), style, (max(sw, dx)-dx)/2, (max(sh, dy)-dy)/2, dx, dy, 0, 0, w.instance, 0)
	runtime.KeepAlive(name)
	runtime.KeepAlive(caption)
	if w.Handle == 0 {
		w.Error(e)
		return
	}
	init(w)
	user.NewProc("ShowWindow").Call(w.Handle, 1)
	user.NewProc("SetTimer").Call(w.Handle, 1, 350, 0)
	get, dialog := user.NewProc("GetMessageW"), user.NewProc("IsDialogMessageW")
	translate, dispatch := user.NewProc("TranslateMessage"), user.NewProc("DispatchMessageW")
	for {
		var msg event
		r, _, _ := get.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if msg.id == 0x100 && (msg.wParam == 13 || msg.wParam == 32) {
			if _, ok := w.buttons[msg.window]; ok {
				if action := w.actions[msg.window]; action != nil {
					action()
				}
				continue
			}
		}
		if r, _, _ := dialog.Call(w.Handle, uintptr(unsafe.Pointer(&msg))); r != 0 {
			continue
		}
		translate.Call(uintptr(unsafe.Pointer(&msg)))
		dispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// Copy uses a selectable edit as a fallback if another app has the clipboard.
func Copy(h uintptr) {
	Focus(h)
	send.Call(h, 0xb1, 0, ^uintptr(0))
	send.Call(h, 0x301, 0, 0)
}

func (w *Window) Address(s string, x, y, dx uintptr) uintptr {
	h := w.Edit(s, x, y, dx, 128)
	send.Call(h, 0xcf, 1, 0)
	return h
}
