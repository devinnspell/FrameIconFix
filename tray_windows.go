package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

// The icon next to the clock: click to open the window, right-click for a menu.

var (
	shell32 = syscall.NewLazyDLL("shell32.dll")

	notifyIcon       = shell32.NewProc("Shell_NotifyIconW")
	registerClass    = user32.NewProc("RegisterClassExW")
	createWindow     = user32.NewProc("CreateWindowExW")
	defWindowProc    = user32.NewProc("DefWindowProcW")
	getMessage       = user32.NewProc("GetMessageW")
	translateMessage = user32.NewProc("TranslateMessage")
	dispatchMessage  = user32.NewProc("DispatchMessageW")
	registerMessage  = user32.NewProc("RegisterWindowMessageW")
	loadImage        = user32.NewProc("LoadImageW")
	systemMetrics    = user32.NewProc("GetSystemMetrics")
	setTimer         = user32.NewProc("SetTimer")
	createMenu       = user32.NewProc("CreatePopupMenu")
	appendMenu       = user32.NewProc("AppendMenuW")
	defaultItem      = user32.NewProc("SetMenuDefaultItem")
	trackMenu        = user32.NewProc("TrackPopupMenu")
	destroyMenu      = user32.NewProc("DestroyMenu")
	cursorPos        = user32.NewProc("GetCursorPos")
	setForeground    = user32.NewProc("SetForegroundWindow")
	postMessage      = user32.NewProc("PostMessageW")
	findWindow       = user32.NewProc("FindWindowW")
	isIconic         = user32.NewProc("IsIconic")
	showWindow       = user32.NewProc("ShowWindow")
	dpiAwareness     = user32.NewProc("SetProcessDpiAwarenessContext")
	moduleHandle     = kernel32.NewProc("GetModuleHandleW")
)

type notifyData struct {
	size        uint32
	hwnd        uintptr
	id          uint32
	flags       uint32
	callback    uint32
	icon        uintptr
	tip         [128]uint16
	state       uint32
	stateMask   uint32
	info        [256]uint16
	version     uint32
	infoTitle   [64]uint16
	infoFlags   uint32
	guid        [16]byte
	balloonIcon uintptr
}

type windowClass struct {
	size       uint32
	style      uint32
	proc       uintptr
	classExtra int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	smallIcon  uintptr
}

type point struct{ x, y int32 }

type message struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
	private uint32
}

// These fail to compile if a layout doesn't match what 64-bit Windows expects.
var (
	_ [976]byte = [unsafe.Sizeof(notifyData{})]byte{}
	_ [40]byte  = [unsafe.Offsetof(notifyData{}.tip)]byte{}
	_ [304]byte = [unsafe.Offsetof(notifyData{}.info)]byte{}
	_ [952]byte = [unsafe.Offsetof(notifyData{}.guid)]byte{}
	_ [80]byte  = [unsafe.Sizeof(windowClass{})]byte{}
	_ [48]byte  = [unsafe.Sizeof(message{})]byte{}
)

const (
	nimAdd, nimModify, nimDelete     = 0, 1, 2
	nifMessage, nifIcon, nifTip      = 1, 2, 4
	nifInfo                          = 0x10
	wmNull, wmTimer, wmTray          = 0, 0x113, 0x8001
	wmLeftUp, wmRightUp, balloonUsed = 0x202, 0x205, 0x405
	menuOpen, menuStartup, menuQuit  = 1, 2, 3
)

type trayIcon struct {
	site    *site
	data    notifyData
	added   bool
	shown   string // current tooltip
	restart uintptr
}

func put(dst []uint16, s string) {
	text, _ := syscall.UTF16FromString(s)
	clear(dst)
	copy(dst[:len(dst)-1], text)
}

func (t *trayIcon) notify(action uintptr, flags uint32) bool {
	d := t.data // a copy, so one-time flags don't stick
	d.flags = flags
	ok, _, _ := notifyIcon.Call(action, uintptr(unsafe.Pointer(&d)))
	return ok != 0
}

// update runs every two seconds: it adds the icon (retrying while Windows is
// still signing in) and keeps the tooltip current.
func (t *trayIcon) update() {
	text := "Frame Icon Fix: " + t.site.app.summary()
	if t.added && text == t.shown {
		return
	}
	put(t.data.tip[:], text)
	if t.added {
		t.notify(nimModify, nifTip)
	} else if t.added = t.notify(nimAdd, nifMessage|nifIcon|nifTip); !t.added {
		return
	}
	t.shown = text
}

func (t *trayIcon) menu(hwnd uintptr) {
	menu, _, _ := createMenu.Call()
	if menu == 0 {
		return
	}
	defer destroyMenu.Call(menu)
	add := func(flags, id uintptr, text string) {
		appendMenu.Call(menu, flags, id, uintptr(unsafe.Pointer(wide(text))))
	}
	checked := uintptr(0)
	if startupEnabled() {
		checked = 8
	}
	add(0, menuOpen, "Open Frame Icon Fix")
	add(1, 0, sentence(t.site.app.summary())) // greyed out: just information
	add(0x800, 0, "")
	if steamVR == 0 {
		add(checked, menuStartup, "Start with Windows")
	}
	add(0, menuQuit, "Quit")
	defaultItem.Call(menu, menuOpen, 0)
	var at point
	cursorPos.Call(uintptr(unsafe.Pointer(&at)))
	setForeground.Call(hwnd) // so the menu closes when you click elsewhere
	const rightButton, returnChoice = 2, 0x100
	choice, _, _ := trackMenu.Call(menu, rightButton|returnChoice, uintptr(at.x), uintptr(at.y), 0, hwnd, 0)
	postMessage.Call(hwnd, wmNull, 0, 0)
	switch choice {
	case menuOpen:
		go openWindow(t.site.url)
	case menuStartup:
		if err := setStartup(checked == 0); err != nil {
			logf("Windows wouldn't save the start-up setting: %v", err)
		}
	case menuQuit:
		t.site.askQuit()
	}
}

func (t *trayIcon) handle(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch {
	case msg == wmTray:
		switch lParam & 0xffff {
		case wmLeftUp, balloonUsed:
			go openWindow(t.site.url)
		case wmRightUp:
			t.menu(hwnd)
		}
		return 0
	case msg == wmTimer:
		t.update()
		return 0
	case msg == t.restart && msg != 0: // Explorer restarted, so icons must be added again
		t.added = false
		t.update()
		return 0
	}
	r, _, _ := defWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}

// startTray returns functions to show a one-time note by the icon and to remove it.
func startTray(s *site) (tell func(title, text string), remove func()) {
	t := &trayIcon{site: s}
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		instance, _, _ := moduleHandle.Call(0)
		width, _, _ := systemMetrics.Call(49)
		height, _, _ := systemMetrics.Call(50)
		icon, _, _ := loadImage.Call(instance, 1, 1, width, height, 0)
		t.restart, _, _ = registerMessage.Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
		class := windowClass{proc: syscall.NewCallback(t.handle), instance: instance, className: wide("FrameIconFixTray")}
		class.size = uint32(unsafe.Sizeof(class))
		registerClass.Call(uintptr(unsafe.Pointer(&class)))
		hwnd, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class.className)),
			uintptr(unsafe.Pointer(wide("Frame Icon Fix tray"))), 0, 0, 0, 0, 0, 0, 0, instance, 0)
		if hwnd == 0 {
			logf("Couldn't add the icon next to the clock: %v", err)
			close(ready)
			return
		}
		t.data = notifyData{hwnd: hwnd, id: 1, callback: wmTray, icon: icon}
		t.data.size = uint32(unsafe.Sizeof(t.data))
		t.update()
		setTimer.Call(hwnd, 1, 2000, 0)
		close(ready)
		var m message
		for {
			r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			translateMessage.Call(uintptr(unsafe.Pointer(&m)))
			dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	<-ready
	base := notifyData{size: t.data.size, hwnd: t.data.hwnd, id: 1}
	tell = func(title, text string) {
		d := base
		d.flags = nifInfo
		put(d.infoTitle[:], title)
		put(d.info[:], text)
		notifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&d)))
	}
	remove = func() {
		d := base
		notifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&d)))
	}
	return tell, remove
}

// sharpIcons asks Windows for full-resolution icons and menus on scaled screens.
func sharpIcons() {
	if dpiAwareness.Find() == nil {
		dpiAwareness.Call(^uintptr(3)) // per-monitor aware, version 2
	}
}

// closeWindow closes the app's window, if open, once there's nothing behind it.
func closeWindow() {
	hwnd, _, _ := findWindow.Call(uintptr(unsafe.Pointer(wide("Chrome_WidgetWin_1"))), uintptr(unsafe.Pointer(wide("Frame Icon Fix"))))
	if hwnd != 0 {
		postMessage.Call(hwnd, 0x10, 0, 0)
	}
}

// focusWindow brings the app's window forward if it's already open.
func focusWindow() bool {
	hwnd, _, _ := findWindow.Call(uintptr(unsafe.Pointer(wide("Chrome_WidgetWin_1"))), uintptr(unsafe.Pointer(wide("Frame Icon Fix"))))
	if hwnd == 0 {
		return false
	}
	if minimized, _, _ := isIconic.Call(hwnd); minimized != 0 {
		showWindow.Call(hwnd, 9)
	}
	setForeground.Call(hwnd)
	return true
}
