// Package tray shows the Windows notification-area icon for BloxFarmBot: left-click opens the window, right-click
// shows a small menu (open / stop all / quit). It is self-contained Win32 plumbing (no project imports).
package tray

import (
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Actions are what the icon and menu do. They run on the tray's own message-loop thread, so they must be safe to
// call from another goroutine.
type Actions struct {
	Show    func()
	StopAll func()
	Quit    func()
}

// Tray owns one hidden top-level window on a locked OS thread; its message loop receives the icon callbacks.
type Tray struct {
	mu      sync.Mutex
	hwnd    uintptr
	done    chan struct{}
	actions Actions
	icon    uintptr
	iconOwn bool // extracted from our exe (we destroy it); false = shared stock icon (leave it alone)
	stopped bool
}

var current atomic.Pointer[Tray] // the window procedure reads this (the tray thread owns the window)
var wndProcCb = syscall.NewCallback(wndProc)

// Start creates the tray icon and starts its message loop on a dedicated thread. It returns once the icon is added.
func Start(a Actions) *Tray {
	t := &Tray{actions: a, done: make(chan struct{})}
	ready := make(chan struct{})
	go t.run(ready)
	<-ready
	return t
}

// Stop removes the icon, destroys the icon handle, asks the window to close, and waits (up to 1 s) for the loop to end.
func (t *Tray) Stop() {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		return
	}
	t.stopped = true
	hwnd, icon, owned, done := t.hwnd, t.icon, t.iconOwn, t.done
	t.mu.Unlock()
	if hwnd != 0 {
		nid := notifyIconDataW{cbSize: uint32(unsafe.Sizeof(notifyIconDataW{})), hWnd: hwnd, uID: trayIconID}
		pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	}
	if owned && icon != 0 {
		pDestroyIcon.Call(icon)
	}
	if hwnd != 0 {
		pPostMessageW.Call(hwnd, wmTrayQuit, 0, 0)
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}
}

func (t *Tray) run(ready chan struct{}) {
	runtime.LockOSThread()
	defer close(t.done)
	inst, _, _ := pGetModuleHandleW.Call(0)
	name, _ := syscall.UTF16PtrFromString("BFBTray")
	wc := wndClassEx{size: uint32(unsafe.Sizeof(wndClassEx{})), wndProc: wndProcCb, instance: inst, className: name}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(name)), 0, wsPopup, 0, 0, 0, 0, 0, 0, inst, 0)
	icon, owned := loadIcon()
	t.mu.Lock()
	t.hwnd, t.icon, t.iconOwn = hwnd, icon, owned
	t.mu.Unlock()
	if hwnd != 0 {
		nid := t.notifyData()
		pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	}
	current.Store(t)
	close(ready)

	var m msgT
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	current.Store(nil)
	if hwnd != 0 {
		pDestroyWindow.Call(hwnd)
	}
}

func (t *Tray) notifyData() notifyIconDataW {
	t.mu.Lock()
	hwnd, icon := t.hwnd, t.icon
	t.mu.Unlock()
	nid := notifyIconDataW{
		cbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:             hwnd,
		uID:              trayIconID,
		uFlags:           nifMessage | nifIcon | nifTip,
		uCallbackMessage: wmCallback,
		hIcon:            icon,
	}
	tip, _ := syscall.UTF16FromString("BloxFarmBot")
	copy(nid.szTip[:], tip)
	return nid
}

// loadIcon asks the executable for its first icon; if there is none, falls back to the stock application icon
// (which is shared and must not be destroyed, hence the bool).
func loadIcon() (uintptr, bool) {
	if exe, err := os.Executable(); err == nil {
		if u, err := syscall.UTF16PtrFromString(exe); err == nil {
			var large uintptr
			n, _, _ := pExtractIconExW.Call(uintptr(unsafe.Pointer(u)), 0, uintptr(unsafe.Pointer(&large)), 0, 1)
			if n > 0 && large != 0 {
				return large, true
			}
		}
	}
	h, _, _ := pLoadIconW.Call(0, idiApplication)
	return h, false
}

func wndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmCallback:
		t := current.Load()
		if t == nil {
			return 0
		}
		switch lparam & 0xFFFF {
		case wmLButtonUp:
			call(t.actions.Show)
		case wmRButtonUp:
			popupMenu(t, hwnd)
		}
		return 0
	case wmTrayQuit:
		pDestroyWindow.Call(hwnd)
		pPostQuitMessage.Call(0)
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func call(fn func()) {
	if fn != nil {
		fn()
	}
}

func popupMenu(t *Tray, hwnd uintptr) {
	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	add := func(id uintptr, label string) {
		u, _ := syscall.UTF16PtrFromString(label)
		pAppendMenuW.Call(menu, mfString, id, uintptr(unsafe.Pointer(u)))
	}
	add(1, "เปิด BloxFarmBot")
	add(2, "หยุดทั้งหมด")
	pAppendMenuW.Call(menu, mfSeparator, 0, 0)
	add(3, "ปิดโปรแกรม")
	pSetForegroundWindow.Call(hwnd)
	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	cmd, _, _ := pTrackPopupMenu.Call(menu, tpmReturnCmd|tpmNonNotify|tpmRightButton, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
	pPostMessageW.Call(hwnd, wmNull, 0, 0)
	pDestroyMenu.Call(menu)
	switch cmd {
	case 1:
		call(t.actions.Show)
	case 2:
		call(t.actions.StopAll)
	case 3:
		call(t.actions.Quit)
	}
}

// ---------------------------------------------------------------- win32 plumbing

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	pRegisterClassExW    = user32.NewProc("RegisterClassExW")
	pCreateWindowExW     = user32.NewProc("CreateWindowExW")
	pDefWindowProcW      = user32.NewProc("DefWindowProcW")
	pDestroyWindow       = user32.NewProc("DestroyWindow")
	pGetMessageW         = user32.NewProc("GetMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessageW    = user32.NewProc("DispatchMessageW")
	pPostMessageW        = user32.NewProc("PostMessageW")
	pPostQuitMessage     = user32.NewProc("PostQuitMessage")
	pLoadIconW           = user32.NewProc("LoadIconW")
	pDestroyIcon         = user32.NewProc("DestroyIcon")
	pCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	pAppendMenuW         = user32.NewProc("AppendMenuW")
	pTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	pDestroyMenu         = user32.NewProc("DestroyMenu")
	pSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	pGetCursorPos        = user32.NewProc("GetCursorPos")

	pShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")
	pExtractIconExW   = shell32.NewProc("ExtractIconExW")

	pGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmDestroy      = 0x0002
	wmNull         = 0x0000
	wmLButtonUp    = 0x0202
	wmRButtonUp    = 0x0205
	wmApp          = 0x8000
	wmCallback     = wmApp + 1
	wmTrayQuit     = wmApp + 2
	wsPopup        = 0x80000000
	idiApplication = 32512 // IDI_APPLICATION

	nimAdd     = 0
	nimDelete  = 2
	nifMessage = 1
	nifIcon    = 2
	nifTip     = 4
	trayIconID = 1

	mfString       = 0
	mfSeparator    = 0x800
	tpmReturnCmd   = 0x100
	tpmNonNotify   = 0x80
	tpmRightButton = 0x2
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSm     uintptr
}

type point struct{ x, y int32 }

type msgT struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// notifyIconDataW matches NOTIFYICONDATAW on x64 (full V3 layout; the fields past szTip stay zero).
type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uTimeoutVersion  uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         guid
	hBalloonIcon     uintptr
}
