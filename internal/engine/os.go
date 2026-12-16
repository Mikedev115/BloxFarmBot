package engine

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"bloxfarmbot/internal/winapi"
)

// OS is everything the scheduler needs from Windows. WinOS is the real thing, SimOS the test/dry-run double.
type OS interface {
	CursorPos() (int, int)
	MoveTo(x, y int) error
	MouseButton(button string, down bool) error
	Wheel(steps int) error
	Key(vk int, down bool) error
	// Touch is the bot's pointer: no glide, no pressed mouse button. (Windows still turns a tap into a click at that
	// point and parks the system cursor there, so the scheduler gives the cursor back afterwards.) RootWindowAt says
	// which top-level window a touch at (x,y) would reach (0 = none), so a tap is only sent when the target is on top.
	TouchDown(x, y int) error
	TouchUp(x, y int) error
	TouchMove(x, y int) error
	RootWindowAt(x, y int) uintptr
	IsMinimized(hwnd uintptr) bool
	UserButtonsDown() bool // a physical mouse button is held right now (the user is clicking / dragging)

	ForegroundHWND() uintptr
	Foreground() winapi.Window
	Windows() []winapi.Window
	ClientRect(hwnd uintptr) (winapi.Rect, bool)
	IsWindow(hwnd uintptr) bool
	Activate(hwnd uintptr) bool
	Minimize(hwnd uintptr) bool
	Monitors() []winapi.Monitor
	OwnPID() uint32
}

// WinOS forwards to the real Win32 calls.
type WinOS struct{}

func (WinOS) CursorPos() (int, int)                 { return winapi.CursorPos() }
func (WinOS) MoveTo(x, y int) error                 { return winapi.MoveTo(x, y) }
func (WinOS) MouseButton(b string, down bool) error { return winapi.MouseButton(b, down) }
func (WinOS) Wheel(n int) error                     { return winapi.Wheel(n) }
func (WinOS) Key(vk int, down bool) error           { return winapi.Key(vk, down) }
func (WinOS) TouchDown(x, y int) error              { return winapi.TouchDown(x, y) }
func (WinOS) TouchMove(x, y int) error              { return winapi.TouchMove(x, y) }
func (WinOS) TouchUp(x, y int) error                { return winapi.TouchUp(x, y) }
func (WinOS) RootWindowAt(x, y int) uintptr         { return winapi.RootWindowAt(x, y) }
func (WinOS) IsMinimized(h uintptr) bool            { return winapi.IsMinimized(h) }
func (WinOS) UserButtonsDown() bool {
	return winapi.KeyDown(0x01) || winapi.KeyDown(0x02) || winapi.KeyDown(0x04)
}
func (WinOS) ForegroundHWND() uintptr                  { return winapi.ForegroundHWND() }
func (WinOS) Foreground() winapi.Window                { return winapi.Foreground() }
func (WinOS) Windows() []winapi.Window                 { return winapi.Windows() }
func (WinOS) ClientRect(h uintptr) (winapi.Rect, bool) { return winapi.ClientRect(h) }
func (WinOS) IsWindow(h uintptr) bool                  { return winapi.IsWindow(h) }
func (WinOS) Minimize(h uintptr) bool                  { return winapi.Minimize(h) }
func (WinOS) Activate(h uintptr) bool                  { return winapi.Activate(h) }
func (WinOS) Monitors() []winapi.Monitor               { return winapi.Monitors() }
func (WinOS) OwnPID() uint32                           { return winapi.OwnPID() }

// ---------------------------------------------------------------- simulator

// Event is one recorded input or focus change (dry-run timeline / test assertions).
type Event struct {
	T    time.Duration
	Kind string // move | down | up | key_down | key_up | wheel | activate
	A, B int
	S    string
}

func (e Event) String() string {
	return fmt.Sprintf("%8.1fms %-9s %d %d %s", float64(e.T)/1e6, e.Kind, e.A, e.B, e.S)
}

// SimWindow is a fake top-level window. Client is its client area in screen coordinates.
type SimWindow struct {
	winapi.Window
	Client winapi.Rect
}

// SimOS is an in-memory Windows. Safe for concurrent use.
type SimOS struct {
	mu             sync.Mutex
	clock          Clock
	start          time.Time
	Wins           []SimWindow
	Fg             uintptr
	Cursor         [2]int
	Mons           []winapi.Monitor
	Pid            uint32
	NoActivate     map[uintptr]bool // windows that refuse focus
	Minimized      map[uintptr]bool // windows sitting on the taskbar
	Events         []Event
	Down           map[int]int // key -> down minus up
	Buttons        map[string]int
	Touch          int   // fingers down minus up
	TouchWarps     bool  // a tap drags the cursor to the tapped point (what Windows really does)
	TouchActivates bool  // a tap makes the tapped window the foreground window
	UserDown       bool  // the user is holding a mouse button
	FailInput      error // returned by the next input call when set
	// Drift simulates a game / a hand pulling the cursor after we move it: each MoveTo lands off by Drift while
	// DriftBudget != 0 (-1 = always, n > 0 = the next n moves).
	Drift       [2]int
	DriftBudget int
	// Over[h] = another window that covers window h (RootWindowAt returns it instead of h).
	Over map[uintptr]uintptr
}

func NewSimOS(c Clock) *SimOS {
	return &SimOS{
		clock: c, start: c.Now(), Pid: 4242,
		Mons:       []winapi.Monitor{{Index: 0, Rect: winapi.Rect{L: 0, T: 0, R: 2560, B: 1600}, Primary: true}},
		NoActivate: map[uintptr]bool{}, Minimized: map[uintptr]bool{}, Down: map[int]int{}, Buttons: map[string]int{},
	}
}

func (o *SimOS) rec(kind string, a, b int, s string) {
	o.Events = append(o.Events, Event{T: o.clock.Now().Sub(o.start), Kind: kind, A: a, B: b, S: s})
}

func (o *SimOS) fail() error {
	if o.FailInput != nil {
		e := o.FailInput
		o.FailInput = nil
		return e
	}
	return nil
}

func (o *SimOS) Snapshot() []Event {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]Event(nil), o.Events...)
}

func (o *SimOS) SetForeground(h uintptr) { o.mu.Lock(); o.Fg = h; o.mu.Unlock() }

func (o *SimOS) CursorPos() (int, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.Cursor[0], o.Cursor[1]
}
func (o *SimOS) MoveTo(x, y int) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.fail(); err != nil {
		return err
	}
	o.Cursor = [2]int{x, y}
	if o.DriftBudget != 0 {
		o.Cursor[0] += o.Drift[0]
		o.Cursor[1] += o.Drift[1]
		if o.DriftBudget > 0 {
			o.DriftBudget--
		}
	}
	o.rec("move", x, y, "")
	return nil
}
func (o *SimOS) MouseButton(b string, down bool) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.fail(); err != nil {
		return err
	}
	if down {
		o.Buttons[b]++
		o.rec("down", o.Cursor[0], o.Cursor[1], b)
	} else {
		o.Buttons[b]--
		o.rec("up", o.Cursor[0], o.Cursor[1], b)
	}
	return nil
}
func (o *SimOS) Wheel(n int) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.fail(); err != nil {
		return err
	}
	o.rec("wheel", n, 0, "")
	return nil
}
func (o *SimOS) Key(vk int, down bool) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.fail(); err != nil {
		return err
	}
	if down {
		o.Down[vk]++
		o.rec("key_down", vk, 0, "")
	} else {
		o.Down[vk]--
		o.rec("key_up", vk, 0, "")
	}
	return nil
}
func (o *SimOS) TouchDown(x, y int) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.fail(); err != nil {
		return err
	}
	o.Touch++
	o.rec("tdown", x, y, "")
	return nil
}
func (o *SimOS) TouchMove(x, y int) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.fail(); err != nil {
		return err
	}
	o.rec("tmove", x, y, "")
	return nil
}
func (o *SimOS) TouchUp(x, y int) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.fail(); err != nil {
		return err
	}
	o.Touch--
	o.rec("tup", x, y, "")
	if o.TouchWarps {
		o.Cursor = [2]int{x, y}
	}
	if o.TouchActivates { // Windows activates the tapped window
		for _, w := range o.Wins {
			if w.Client.Contains(x, y) && !o.NoActivate[w.HWND] {
				o.Fg = w.HWND
			}
		}
	}
	return nil
}
func (o *SimOS) RootWindowAt(x, y int) uintptr {
	o.mu.Lock()
	defer o.mu.Unlock()
	hit := func(w SimWindow) uintptr {
		if c := o.Over[w.HWND]; c != 0 {
			return c
		}
		return w.HWND
	}
	for _, w := range o.Wins { // the foreground window is on top of everything
		if w.HWND == o.Fg && w.Client.Contains(x, y) {
			return hit(w)
		}
	}
	for i := len(o.Wins) - 1; i >= 0; i-- { // otherwise later windows sit above earlier ones
		if w := o.Wins[i]; w.Client.Contains(x, y) {
			return hit(w)
		}
	}
	return 0
}
func (o *SimOS) IsMinimized(h uintptr) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.Minimized[h]
}
func (o *SimOS) Minimize(h uintptr) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, w := range o.Wins {
		if w.HWND == h {
			o.Minimized[h] = true
			o.rec("minimize", int(h), 0, w.Title)
			return true
		}
	}
	return false
}
func (o *SimOS) UserButtonsDown() bool   { o.mu.Lock(); defer o.mu.Unlock(); return o.UserDown }
func (o *SimOS) ForegroundHWND() uintptr { o.mu.Lock(); defer o.mu.Unlock(); return o.Fg }
func (o *SimOS) Foreground() winapi.Window {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, w := range o.Wins {
		if w.HWND == o.Fg {
			return w.Window
		}
	}
	return winapi.Window{}
}
func (o *SimOS) Windows() []winapi.Window {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]winapi.Window, 0, len(o.Wins))
	for _, w := range o.Wins {
		out = append(out, w.Window)
	}
	return out
}
func (o *SimOS) ClientRect(h uintptr) (winapi.Rect, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, w := range o.Wins {
		if w.HWND == h {
			return w.Client, true
		}
	}
	return winapi.Rect{}, false
}
func (o *SimOS) IsWindow(h uintptr) bool { _, ok := o.ClientRect(h); return ok }
func (o *SimOS) Activate(h uintptr) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.NoActivate[h] {
		return false
	}
	for _, w := range o.Wins {
		if w.HWND == h {
			if o.Minimized[h] { // Windows restores a minimized window before it can take focus
				delete(o.Minimized, h)
				o.rec("restore", int(h), 0, w.Title)
			}
			o.Fg = h
			o.rec("activate", int(h), 0, w.Title)
			return true
		}
	}
	return false
}
func (o *SimOS) Monitors() []winapi.Monitor { return o.Mons }
func (o *SimOS) OwnPID() uint32             { return o.Pid }

var errSim = errors.New("sim: input failed")
