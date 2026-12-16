// Package winapi is a thin wrapper over the Win32 calls the bot needs.
//
// Coordinate rule: every x/y is in virtual-screen *physical* pixels (origin = top-left of the primary
// monitor, negative values allowed). The process must be per-monitor-DPI aware (SetDPIAware).
package winapi

import (
	"errors"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	winmm    = windows.NewLazySystemDLL("winmm.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")

	pSendInput           = user32.NewProc("SendInput")
	pGetCursorPos        = user32.NewProc("GetCursorPos")
	pGetAsyncKeyState    = user32.NewProc("GetAsyncKeyState")
	pMapVirtualKeyW      = user32.NewProc("MapVirtualKeyW")
	pGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	pEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	pGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
	pEnumWindows         = user32.NewProc("EnumWindows")
	pIsWindow            = user32.NewProc("IsWindow")
	pIsWindowVisible     = user32.NewProc("IsWindowVisible")
	pIsIconic            = user32.NewProc("IsIconic")
	// InternalGetWindowText reads the title straight from the window structure. GetWindowText would SEND a message to
	// the owning thread when the window belongs to another thread — and a window of our own app's UI thread that is
	// busy waiting for us is a deadlock (found with a goroutine dump). Never use GetWindowText from worker threads.
	pGetWindowTextW         = user32.NewProc("InternalGetWindowText")
	pGetWindowRect          = user32.NewProc("GetWindowRect")
	pGetClientRect          = user32.NewProc("GetClientRect")
	pClientToScreen         = user32.NewProc("ClientToScreen")
	pGetWindowLongPtrW      = user32.NewProc("GetWindowLongPtrW")
	pGetWindow              = user32.NewProc("GetWindow")
	pGetForegroundWindow    = user32.NewProc("GetForegroundWindow")
	pSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	pBringWindowToTop       = user32.NewProc("BringWindowToTop")
	pShowWindow             = user32.NewProc("ShowWindow")
	pGetWindowThreadProcess = user32.NewProc("GetWindowThreadProcessId")
	pAttachThreadInput      = user32.NewProc("AttachThreadInput")
	pSetProcessDpiAwareCtx  = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetProcessDPIAware     = user32.NewProc("SetProcessDPIAware")
	pKeybdEvent             = user32.NewProc("keybd_event")

	pGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")
	pTimeBeginPeriod    = winmm.NewProc("timeBeginPeriod")
	pTimeEndPeriod      = winmm.NewProc("timeEndPeriod")
	pDwmGetWindowAttr   = dwmapi.NewProc("DwmGetWindowAttribute")
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	evMove, evAbsolute, evVirtualDesk = 0x0001, 0x8000, 0x4000
	evLeftDown, evLeftUp              = 0x0002, 0x0004
	evRightDown, evRightUp            = 0x0008, 0x0010
	evMiddleDown, evMiddleUp          = 0x0020, 0x0040
	evWheel                           = 0x0800
	wheelDelta                        = 120
	keyUp, keyExtended                = 0x0002, 0x0001

	smXVirtual, smYVirtual, smCXVirtual, smCYVirtual = 76, 77, 78, 79
	monitorPrimary                                   = 1

	gwlExStyle                            = ^uintptr(19) // (int)-20 as a uintptr
	wsExToolWindow, wsExAppWindow         = 0x80, 0x40000
	gwOwner                               = 4
	swRestore                             = 9
	swMinimize                            = 6
	dwmaCloaked                           = 14
	processQueryLimited                   = 0x1000
	vkMenu                                = 0x12
	keyeventfKeyUp                        = 0x2
	dpiAwarenessPerMonitorV2      uintptr = ^uintptr(3) // (HANDLE)-4
)

// ---------------------------------------------------------------- types

type Rect struct{ L, T, R, B int }

func (r Rect) W() int { return r.R - r.L }
func (r Rect) H() int { return r.B - r.T }
func (r Rect) Contains(x, y int) bool {
	return x >= r.L && x < r.R && y >= r.T && y < r.B
}

type Monitor struct {
	Index   int
	Rect    Rect
	Primary bool
}

type Window struct {
	HWND      uintptr
	PID       uint32
	Title     string
	Program   string // executable base name, e.g. "notepad.exe"
	Path      string // full path of the executable (used to extract its icon)
	Rect      Rect
	Minimized bool
}

type mouseInput struct {
	dx, dy                   int32
	mouseData, flags, timeMs uint32
	extra                    uintptr
}

type keyInput struct {
	vk, scan      uint16
	flags, timeMs uint32
	extra         uintptr
	_             [8]byte // pad the union to the size of MOUSEINPUT
}

// Both INPUT layouts are 40 bytes on amd64: DWORD type + 4 bytes padding + 32 byte union.
type inputMouse_ struct {
	typ uint32
	_   [4]byte
	mi  mouseInput
}

type inputKey_ struct {
	typ uint32
	_   [4]byte
	ki  keyInput
}

type winRect struct{ left, top, right, bottom int32 }
type point struct{ x, y int32 }
type monitorInfo struct {
	size    uint32
	monitor winRect
	work    winRect
	flags   uint32
}

func toRect(r winRect) Rect { return Rect{int(r.left), int(r.top), int(r.right), int(r.bottom)} }

// ---------------------------------------------------------------- process setup

// SetDPIAware makes the process per-monitor-v2 DPI aware (so coordinates are physical pixels).
func SetDPIAware() bool {
	if r, _, _ := pSetProcessDpiAwareCtx.Call(dpiAwarenessPerMonitorV2); r != 0 {
		return true
	}
	r, _, _ := pSetProcessDPIAware.Call()
	return r != 0
}

// HighResTimer raises the system timer resolution; call the returned func to restore it.
func HighResTimer(ms uint32) func() {
	pTimeBeginPeriod.Call(uintptr(ms))
	return func() { pTimeEndPeriod.Call(uintptr(ms)) }
}

// ---------------------------------------------------------------- monitors

// Win32 enumeration callbacks get their output slot through package state (guarded by enumMu) instead of an
// lparam pointer: Go stacks can move, so handing the OS a raw pointer to a local is unsafe.
var (
	enumMu       sync.Mutex // guards curWindowSet (window enumeration)
	monMu        sync.Mutex // guards curMonitors — separate, so a slow window enumeration can never block monitor queries
	curMonitors  *[]Monitor
	curWindowSet *enumState
)

var monitorsCb = syscall.NewCallback(func(hmon, hdc, rc, lparam uintptr) uintptr {
	list := curMonitors
	mi := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if r, _, _ := pGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); r != 0 {
		*list = append(*list, Monitor{Rect: toRect(mi.monitor), Primary: mi.flags&monitorPrimary != 0})
	}
	return 1
})

// Monitors returns connected monitors: primary first, then left-to-right, top-to-bottom. Index is stable per layout.
func Monitors() []Monitor {
	monMu.Lock()
	list := []Monitor{}
	curMonitors = &list
	pEnumDisplayMonitors.Call(0, 0, monitorsCb, 0)
	curMonitors = nil
	monMu.Unlock()
	// stable sort: primary first, then by left, top
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && monitorLess(list[j], list[j-1]); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	for i := range list {
		list[i].Index = i
	}
	return list
}

func monitorLess(a, b Monitor) bool {
	if a.Primary != b.Primary {
		return a.Primary
	}
	if a.Rect.L != b.Rect.L {
		return a.Rect.L < b.Rect.L
	}
	return a.Rect.T < b.Rect.T
}

func metric(i int) int { r, _, _ := pGetSystemMetrics.Call(uintptr(i)); return int(int32(r)) }

func VirtualScreen() Rect {
	x, y := metric(smXVirtual), metric(smYVirtual)
	return Rect{x, y, x + metric(smCXVirtual), y + metric(smCYVirtual)}
}

// ToAbsolute maps a virtual-screen pixel into SendInput's 0..65535 range over the virtual desktop.
func ToAbsolute(x, y int, v Rect) (int, int) {
	w, h := max(v.W()-1, 1), max(v.H()-1, 1)
	nx := int(float64(x-v.L)*65535/float64(w) + 0.5)
	ny := int(float64(y-v.T)*65535/float64(h) + 0.5)
	return min(max(nx, 0), 65535), min(max(ny, 0), 65535)
}

// ---------------------------------------------------------------- input

func sendMouse(mi mouseInput) error {
	in := inputMouse_{typ: inputMouse, mi: mi}
	r, _, e := pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	if r != 1 {
		return errors.New("SendInput(mouse) failed: " + e.Error())
	}
	return nil
}

func MoveTo(x, y int) error {
	nx, ny := ToAbsolute(x, y, VirtualScreen())
	return sendMouse(mouseInput{dx: int32(nx), dy: int32(ny), flags: evMove | evAbsolute | evVirtualDesk})
}

func MouseButton(button string, down bool) error {
	flags := map[string][2]uint32{
		"left": {evLeftDown, evLeftUp}, "right": {evRightDown, evRightUp}, "middle": {evMiddleDown, evMiddleUp},
	}[button]
	if flags == [2]uint32{} {
		flags = [2]uint32{evLeftDown, evLeftUp}
	}
	f := flags[1]
	if down {
		f = flags[0]
	}
	return sendMouse(mouseInput{flags: f})
}

func Wheel(steps int) error {
	return sendMouse(mouseInput{mouseData: uint32(int32(steps * wheelDelta)), flags: evWheel})
}

func isExtended(vk int) bool { return vk >= 0x21 && vk <= 0x28 || vk == 0x2D || vk == 0x2E }

// Key sends a key event with both the virtual key and its hardware scan code (some games ignore VK-only events).
func Key(vk int, down bool) error {
	scan, _, _ := pMapVirtualKeyW.Call(uintptr(vk), 0)
	var flags uint32
	if !down {
		flags |= keyUp
	}
	if isExtended(vk) {
		flags |= keyExtended
	}
	in := inputKey_{typ: inputKeyboard, ki: keyInput{vk: uint16(vk), scan: uint16(scan), flags: flags}}
	r, _, e := pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	if r != 1 {
		return errors.New("SendInput(key) failed: " + e.Error())
	}
	return nil
}

func CursorPos() (int, int) {
	var p point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return int(p.x), int(p.y)
}

// KeyDown reports the physical/injected state of a key right now (works while another app has focus).
func KeyDown(vk int) bool {
	r, _, _ := pGetAsyncKeyState.Call(uintptr(vk))
	return uint16(r)&0x8000 != 0
}

// ---------------------------------------------------------------- windows

func windowText(hwnd uintptr) string {
	buf := make([]uint16, 512)
	n, _, _ := pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func windowRect(hwnd uintptr) Rect {
	var r winRect
	pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return toRect(r)
}

func processOf(hwnd uintptr) uint32 {
	var pid uint32
	pGetWindowThreadProcess.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func programOf(pid uint32, cache map[uint32]string) string {
	if cache != nil {
		if p, ok := cache[pid]; ok {
			return p
		}
	}
	name := ""
	if h, err := windows.OpenProcess(processQueryLimited, false, pid); err == nil {
		buf := make([]uint16, 1024)
		n := uint32(len(buf))
		if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) == nil {
			name = windows.UTF16ToString(buf[:n]) // full path; callers derive the base name
		}
		windows.CloseHandle(h)
	}
	if cache != nil {
		cache[pid] = name
	}
	return name
}

func describe(hwnd uintptr, cache map[uint32]string) Window {
	pid := processOf(hwnd)
	iconic, _, _ := pIsIconic.Call(hwnd)
	path := programOf(pid, cache)
	prog := ""
	if path != "" {
		prog = filepath.Base(path)
	}
	return Window{HWND: hwnd, PID: pid, Title: windowText(hwnd), Program: prog, Path: path,
		Rect: windowRect(hwnd), Minimized: iconic != 0}
}

// VisibleRect is the window's real on-screen bounds (without the invisible resize borders Windows 10/11 adds).
func VisibleRect(hwnd uintptr) (Rect, bool) {
	var r winRect
	if hr, _, _ := pDwmGetWindowAttr.Call(hwnd, 9 /*DWMWA_EXTENDED_FRAME_BOUNDS*/, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); hr == 0 {
		return toRect(r), true
	}
	if ok, _, _ := pIsWindow.Call(hwnd); ok == 0 {
		return Rect{}, false
	}
	return windowRect(hwnd), true
}

// IsMinimized: the window is minimised to the taskbar (its old rectangle must not be drawn on).
func IsMinimized(hwnd uintptr) bool { r, _, _ := pIsIconic.Call(hwnd); return r != 0 }

func OwnPID() uint32 { return windows.GetCurrentProcessId() }

func IsWindow(hwnd uintptr) bool { r, _, _ := pIsWindow.Call(hwnd); return r != 0 }

// ForegroundHWND is the cheap check used before every input.
func ForegroundHWND() uintptr { r, _, _ := pGetForegroundWindow.Call(); return r }

func Foreground() Window {
	h := ForegroundHWND()
	if h == 0 {
		return Window{}
	}
	return describe(h, nil)
}

func cloaked(hwnd uintptr) bool {
	var v uint32
	r, _, _ := pDwmGetWindowAttr.Call(hwnd, dwmaCloaked, uintptr(unsafe.Pointer(&v)), 4)
	return r == 0 && v != 0
}

var windowsCb = syscall.NewCallback(func(hwnd, lparam uintptr) uintptr {
	st := curWindowSet
	if vis, _, _ := pIsWindowVisible.Call(hwnd); vis == 0 {
		return 1
	}
	if windowText(hwnd) == "" || cloaked(hwnd) {
		return 1
	}
	ex, _, _ := pGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	if ex&wsExToolWindow != 0 && ex&wsExAppWindow == 0 {
		return 1
	}
	if owner, _, _ := pGetWindow.Call(hwnd, gwOwner); owner != 0 && ex&wsExAppWindow == 0 {
		return 1
	}
	st.list = append(st.list, describe(hwnd, st.cache))
	return 1
})

type enumState struct {
	list  []Window
	cache map[uint32]string
}

// Windows lists visible, titled, top-level application windows in Z-order (topmost first).
func Windows() []Window {
	enumMu.Lock()
	st := &enumState{cache: map[uint32]string{}}
	curWindowSet = st
	pEnumWindows.Call(windowsCb, 0)
	curWindowSet = nil
	enumMu.Unlock()
	return st.list
}

// ClientRect is the window's client area in screen coordinates.
func ClientRect(hwnd uintptr) (Rect, bool) {
	var cr winRect
	if r, _, _ := pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr))); r == 0 {
		return Rect{}, false
	}
	origin := point{}
	if r, _, _ := pClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&origin))); r == 0 {
		return Rect{}, false
	}
	return Rect{int(origin.x), int(origin.y), int(origin.x) + int(cr.right), int(origin.y) + int(cr.bottom)}, true
}

// Minimize sends hwnd back to the taskbar (used after a round that borrowed a minimized target window).
func Minimize(hwnd uintptr) bool {
	if hwnd == 0 || !IsWindow(hwnd) {
		return false
	}
	pShowWindow.Call(hwnd, swMinimize)
	return IsMinimized(hwnd)
}

// Activate brings hwnd to the foreground and reports whether it got there.
func Activate(hwnd uintptr) bool {
	if hwnd == 0 || !IsWindow(hwnd) {
		return false
	}
	if r, _, _ := pIsIconic.Call(hwnd); r != 0 {
		pShowWindow.Call(hwnd, swRestore)
	}
	if ForegroundHWND() == hwnd {
		return true
	}
	if r, _, _ := pSetForegroundWindow.Call(hwnd); r != 0 && ForegroundHWND() == hwnd {
		return true
	}
	// Windows only lets the foreground owner hand focus over: borrow its input queue for a moment.
	fg := ForegroundHWND()
	var fgThread, me uintptr
	if fg != 0 {
		fgThread, _, _ = pGetWindowThreadProcess.Call(fg, 0)
	}
	me, _, _ = pGetCurrentThreadId.Call()
	attached := false
	if fgThread != 0 && fgThread != me {
		r, _, _ := pAttachThreadInput.Call(me, fgThread, 1)
		attached = r != 0
	}
	pBringWindowToTop.Call(hwnd)
	pSetForegroundWindow.Call(hwnd)
	if attached {
		pAttachThreadInput.Call(me, fgThread, 0)
	}
	if ForegroundHWND() == hwnd {
		return true
	}
	// Last resort: a synthetic ALT tap unlocks SetForegroundWindow.
	pKeybdEvent.Call(vkMenu, 0, 0, 0)
	pKeybdEvent.Call(vkMenu, 0, keyeventfKeyUp, 0)
	pSetForegroundWindow.Call(hwnd)
	return ForegroundHWND() == hwnd
}
