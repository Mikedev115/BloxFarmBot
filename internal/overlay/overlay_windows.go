// Package overlay draws the only on-screen sign that the bot is working: a solid frame around every started job's
// target window — the job's colour while it works (including the pauses between clicks), amber while it waits for
// the target to come to the front. The frame, badge and arrow appear only while the job's target window is the
// foreground window (and not minimised): they mark that window alone, and the bot only ever works on a foreground
// target, so nothing floats over another app the moment the user switches away.
//
// Plus the BOT'S OWN CURSOR: a small arrow in the job's colour that sits where the bot last tapped. It is the bot's
// mouse — separate from the user's real cursor, which the bot leaves alone — drawn on screen and in the live preview.
// And one small status badge per job (bottom centre of the target window: "● name · working · N clicks" /
// "● name · waiting …") so it is obvious at a glance that the bot is alive and what it is waiting for.
//
// It is deliberately minimal (the owner wants the lowest possible CPU): no pulse, no click ripples, no animation.
// The windows are created once, moved only when the target window moves, repainted only when their text changes, and
// checked at 2 Hz while a job runs or waits (1 Hz when idle), keeping that cadence even while the target is in the
// background so the overlay returns within one tick of the user coming back. They are click-through and never
// activate (so the foreground-window guard is unaffected). They show up in screenshots unless BFB_OVERLAY_HIDE_FROM_CAPTURE=1.
package overlay

import (
	"math"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"bloxfarmbot/internal/winapi"
)

// JobView is what the overlay needs to know about one job.
type JobView struct {
	ID        string
	Name      string
	Color     string // "#rrggbb"
	State     string // running | waiting_window | stopped
	HWND      uintptr
	Clicks    int
	Reason    string    // why a waiting job waits
	LastClick time.Time // when the bot last did something (zero = not yet)
	LastAct   string    // what it did: "คลิก", "กด e", "ลาก", "เลื่อนล้อ"
}

type Overlay struct {
	get func() []JobView

	mu     sync.Mutex
	owner  uintptr // hidden window that owns the timer; also the target of the quit message
	done   chan struct{}
	bot    map[string][2]int    // job id -> where the bot's cursor is (virtual-screen pixels)
	ringAt map[string]time.Time // job id -> when the last click ring was requested
	drag   map[string]dragState // job id -> current drag trail
}

type dragState struct {
	x0, y0, x1, y1 int
	done           bool
}

// SetBot moves a job's bot cursor (any goroutine). The window is repositioned immediately, not at the next tick.
func (o *Overlay) SetBot(jobID string, x, y int, click bool) {
	o.mu.Lock()
	if o.bot == nil {
		o.bot = map[string][2]int{}
	}
	if click {
		if o.ringAt == nil {
			o.ringAt = map[string]time.Time{}
		}
		o.ringAt[jobID] = time.Now()
	}
	old, had := o.bot[jobID]
	o.bot[jobID] = [2]int{x, y}
	h := o.owner
	o.mu.Unlock()
	if h != 0 && (click || !had || old != [2]int{x, y}) {
		pPostMessageW.Call(h, wmBot, 0, 0)
	}
}

// SetDrag draws / extends the trail line of a drag in progress (done = the finger was lifted; the line fades out soon).
func (o *Overlay) SetDrag(jobID string, x0, y0, x1, y1 int, done bool) {
	o.mu.Lock()
	if o.drag == nil {
		o.drag = map[string]dragState{}
	}
	o.drag[jobID] = dragState{x0, y0, x1, y1, done}
	h := o.owner
	o.mu.Unlock()
	if h != 0 {
		pPostMessageW.Call(h, wmDrag, 0, 0)
	}
}

func New(get func() []JobView) *Overlay { return &Overlay{get: get} }

// Start runs the overlay on its own OS thread (a window and its message loop must live on one thread).
func (o *Overlay) Start() {
	o.done = make(chan struct{})
	ready := make(chan struct{})
	go o.run(ready)
	<-ready
}

func (o *Overlay) Stop() {
	o.mu.Lock()
	h := o.owner
	o.mu.Unlock()
	if h != 0 {
		pPostMessageW.Call(h, wmApp, 0, 0)
		select {
		case <-o.done:
		case <-timeAfterSecond():
		}
	}
}

// ---------------------------------------------------------------- win32 plumbing

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	pRegisterClassExW        = user32.NewProc("RegisterClassExW")
	pCreateWindowExW         = user32.NewProc("CreateWindowExW")
	pDefWindowProcW          = user32.NewProc("DefWindowProcW")
	pDestroyWindow           = user32.NewProc("DestroyWindow")
	pShowWindow              = user32.NewProc("ShowWindow")
	pSetWindowPos            = user32.NewProc("SetWindowPos")
	pSetLayeredWindowAttrs   = user32.NewProc("SetLayeredWindowAttributes")
	pSetWindowDisplayAfinity = user32.NewProc("SetWindowDisplayAffinity")
	pInvalidateRect          = user32.NewProc("InvalidateRect")
	pGetClientRect           = user32.NewProc("GetClientRect")
	pFillRect                = user32.NewProc("FillRect")
	pBeginPaint              = user32.NewProc("BeginPaint")
	pEndPaint                = user32.NewProc("EndPaint")
	pDrawTextW               = user32.NewProc("DrawTextW")
	pSetWindowRgn            = user32.NewProc("SetWindowRgn")
	pSetTimer                = user32.NewProc("SetTimer")
	pKillTimer               = user32.NewProc("KillTimer")
	pGetMessageW             = user32.NewProc("GetMessageW")
	pTranslateMessage        = user32.NewProc("TranslateMessage")
	pDispatchMessageW        = user32.NewProc("DispatchMessageW")
	pPostMessageW            = user32.NewProc("PostMessageW")
	pPostQuitMessage         = user32.NewProc("PostQuitMessage")
	pGetDpiForSystem         = user32.NewProc("GetDpiForSystem")

	pCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	pDeleteObject        = gdi32.NewProc("DeleteObject")
	pCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBmp = gdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject        = gdi32.NewProc("SelectObject")
	pDeleteDC            = gdi32.NewProc("DeleteDC")
	pBitBlt              = gdi32.NewProc("BitBlt")
	pSetTextColor        = gdi32.NewProc("SetTextColor")
	pSetBkMode           = gdi32.NewProc("SetBkMode")
	pCreateFontW         = gdi32.NewProc("CreateFontW")
	pCreateRoundRectRgn  = gdi32.NewProc("CreateRoundRectRgn")
	pEllipse             = gdi32.NewProc("Ellipse")
	pPolygon             = gdi32.NewProc("Polygon")
	pCreatePolygonRgn    = gdi32.NewProc("CreatePolygonRgn")
	pCreateEllipticRgn   = gdi32.NewProc("CreateEllipticRgn")
	pCombineRgn          = gdi32.NewProc("CombineRgn")
	pGetStockObject      = gdi32.NewProc("GetStockObject")

	pGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
)

const (
	wsPopup                                      = 0x80000000
	wsExTopmost, wsExTransparent, wsExToolWindow = 0x8, 0x20, 0x80
	wsExLayered, wsExNoActivate                  = 0x80000, 0x08000000

	wmPaint, wmEraseBkgnd, wmNCHitTest, wmMouseActivate, wmTimer = 0x000F, 0x0014, 0x0084, 0x0021, 0x0113
	wmApp                                                        = 0x8000
	wmBot                                                        = 0x8001
	wmDrag                                                       = 0x8002
	ringMs                                                       = 450 // how long a click ring / a finished drag line stays

	swHide        = 0
	swpNoActivate = 0x0010
	swpShowWindow = 0x0040
	hwndTopmost   = ^uintptr(0) // (HWND)-1
	lwaAlpha      = 0x2
	wdaExclude    = 0x11

	tickActive                                 = 500  // ms between checks while a job runs (follows a moving window)
	tickIdle                                   = 1000 // ms between checks while nothing runs
	edgeThick                                  = 5    // px at 100% scale
	waitColor                                  = "#F59E0B"
	badgeW                                     = 410 // px at 100% scale
	badgeWaitW                                 = 620
	badgeH                                     = 34
	badgeGap                                   = 14 // distance from the bottom of the window
	transparentBk                              = 1
	nullPen                                    = 8
	dtVCent, dtSingle, dtNoClip, dtEndEllipsis = 0x4, 0x20, 0x100, 0x8000
	maxFrames                                  = 4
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
type rect struct{ l, t, r, b int32 }
type paintStruct struct {
	hdc      uintptr
	erase    int32
	paint    rect
	restore  int32
	incUpd   int32
	reserved [32]byte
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

func parseColor(hex string) uint32 {
	if len(hex) != 7 || hex[0] != '#' {
		return 0x00c5a122 // fallback green-ish
	}
	var v [3]uint32
	for i := 0; i < 3; i++ {
		var n uint32
		for _, c := range hex[1+i*2 : 3+i*2] {
			n <<= 4
			switch {
			case c >= '0' && c <= '9':
				n |= uint32(c - '0')
			case c >= 'a' && c <= 'f':
				n |= uint32(c-'a') + 10
			case c >= 'A' && c <= 'F':
				n |= uint32(c-'A') + 10
			}
		}
		v[i] = n
	}
	return v[0] | v[1]<<8 | v[2]<<16 // COLORREF 0x00BBGGRR
}

// ---------------------------------------------------------------- window items

type item struct {
	badge   bool      // a text badge instead of a plain colour strip
	arrow   bool      // the bot cursor
	flashAt time.Time // the bot just clicked: the arrow shows white until a moment later
	text    string    // badge text
	dot     uint32    // badge dot colour
	hwnd    uintptr
	brush   uintptr
	color   uint32
	visible bool
	r       rect  // last placed rect
	rw, rh  int32 // last window-region size in px (badge)
}

type state struct {
	o        *Overlay
	scale    float64
	items    map[uintptr]*item
	frames   [maxFrames][4]*item // [job slot][edge]
	badges   [maxFrames]*item
	arrows   [maxFrames]*item
	rings    [maxFrames]*item
	lines    [maxFrames]*item
	slotCol  [maxFrames]string
	shown    [maxFrames]bool   // the slot has a visible target window (set by tick)
	slotID   [maxFrames]string // job id per slot (set by tick)
	font     uintptr
	exclude  bool
	interval uintptr
	owner    uintptr
}

var cur *state // owned by the overlay thread; the window procedure reads it

var wndProcCb = syscall.NewCallback(wndProc)

func wndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	s := cur
	switch msg {
	case wmNCHitTest:
		return ^uintptr(0) // HTTRANSPARENT: clicks fall through to the app underneath
	case wmMouseActivate:
		return 3 // MA_NOACTIVATE
	case wmEraseBkgnd:
		if s != nil {
			if it := s.items[hwnd]; it != nil && it.brush != 0 {
				var rc rect
				pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
				pFillRect.Call(wparam, uintptr(unsafe.Pointer(&rc)), it.brush)
			}
		}
		return 1
	case wmPaint:
		if s != nil {
			if it := s.items[hwnd]; it != nil && it.badge {
				s.paintBadge(it)
				return 0
			}
			if it := s.items[hwnd]; it != nil && it.arrow {
				s.paintArrow(it)
				return 0
			}
		}
	case wmTimer:
		if s != nil {
			if wparam == 2 { // one-shot: click rings and finished drag lines expire
				pKillTimer.Call(s.owner, 2)
				s.expire()
			} else {
				s.tick()
			}
		}
		return 0
	case wmDrag:
		if s != nil {
			s.ensureKnown()
			s.updateDrags()
		}
		return 0
	case wmBot:
		if s != nil {
			s.ensureKnown()
			s.moveArrows()
		}
		return 0
	case wmApp:
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func (o *Overlay) run(ready chan struct{}) {
	lockThread()
	defer close(o.done)
	inst, _, _ := pGetModuleHandleW.Call(0)
	name, _ := syscall.UTF16PtrFromString("BFBOverlay")
	wc := wndClassEx{size: uint32(unsafe.Sizeof(wndClassEx{})), wndProc: wndProcCb, instance: inst, className: name}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	dpi, _, _ := pGetDpiForSystem.Call()
	if dpi == 0 {
		dpi = 96
	}
	s := &state{o: o, scale: float64(dpi) / 96, items: map[uintptr]*item{}, exclude: os.Getenv("BFB_OVERLAY_HIDE_FROM_CAPTURE") != ""}
	cur = s
	owner := s.newItem(0) // never shown: it only owns the timer
	s.owner = owner.hwnd
	face, _ := syscall.UTF16PtrFromString("Leelawadee UI") // Latin + Thai in one font
	s.font, _, _ = pCreateFontW.Call(uintptr(-int(math.Round(14*s.scale))), 0, 0, 0, 700, 0, 0, 0, 1, 0, 0, 5 /*ANTIALIASED*/, 0,
		uintptr(unsafe.Pointer(face)))
	o.mu.Lock()
	o.owner = owner.hwnd
	o.mu.Unlock()
	s.arm(tickIdle)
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
	for h, it := range s.items {
		pDestroyWindow.Call(h)
		if it.brush != 0 {
			pDeleteObject.Call(it.brush)
		}
	}
	pDeleteObject.Call(s.font)
	cur = nil
}

func (s *state) newItem(color uint32) *item {
	cls, _ := syscall.UTF16PtrFromString("BFBOverlay")
	inst, _, _ := pGetModuleHandleW.Call(0)
	ex := uintptr(wsExTopmost | wsExTransparent | wsExToolWindow | wsExLayered | wsExNoActivate)
	h, _, _ := pCreateWindowExW.Call(ex, uintptr(unsafe.Pointer(cls)), 0, wsPopup, 0, 0, 10, 10, 0, 0, inst, 0)
	it := &item{hwnd: h, color: color}
	it.brush, _, _ = pCreateSolidBrush.Call(uintptr(color))
	s.items[h] = it
	pSetLayeredWindowAttrs.Call(h, 0, 255, lwaAlpha)
	if s.exclude {
		pSetWindowDisplayAfinity.Call(h, wdaExclude) // Win10 2004+; ignored (fails harmlessly) on older builds
	}
	return it
}

func (s *state) arm(ms uintptr) {
	if s.interval != ms {
		s.interval = ms
		pSetTimer.Call(s.owner, 1, ms, 0)
	}
}

func (s *state) setColor(it *item, c uint32) {
	if it.color == c {
		return
	}
	it.color = c
	if it.brush != 0 {
		pDeleteObject.Call(it.brush)
	}
	it.brush, _, _ = pCreateSolidBrush.Call(uintptr(c))
	pInvalidateRect.Call(it.hwnd, 0, 1)
}

func (s *state) place(it *item, r rect) {
	if it.visible && it.r == r {
		return
	}
	pSetWindowPos.Call(it.hwnd, hwndTopmost, uintptr(r.l), uintptr(r.t), uintptr(r.r-r.l), uintptr(r.b-r.t), swpNoActivate|swpShowWindow)
	it.r, it.visible = r, true
}

func (s *state) hide(it *item) {
	if it.visible {
		pShowWindow.Call(it.hwnd, swHide)
		it.visible = false
	}
}

// ---------------------------------------------------------------- tick

func (s *state) tick() {
	views := s.o.get()
	active := false
	for i := 0; i < maxFrames; i++ {
		var v JobView
		if i < len(views) {
			v = views[i]
		}
		jobOn := (v.State == "running" || v.State == "waiting_window") && v.HWND != 0
		if jobOn {
			active = true // keep the 2 Hz tick while the job runs or waits, even in the background
		}
		vr, ok := rect{}, false
		if jobOn && winapi.ForegroundHWND() == v.HWND && !winapi.IsMinimized(v.HWND) {
			if r, found := winapi.VisibleRect(v.HWND); found && r.W() > 40 && r.H() > 40 {
				vr, ok = rect{int32(r.L), int32(r.T), int32(r.R), int32(r.B)}, true
			}
		}
		t := int32(math.Round(edgeThick * s.scale))
		col := v.Color // job colour = working (also while waiting between clicks); amber = waiting for the target to be in front
		if v.State == "waiting_window" {
			col = waitColor
		}
		for e := 0; e < 4; e++ {
			if ok && s.frames[i][e] == nil {
				s.frames[i][e] = s.newItem(0)
			}
			it := s.frames[i][e]
			if it == nil {
				continue
			}
			if !ok {
				s.hide(it)
				continue
			}
			var r rect
			switch e {
			case 0:
				r = rect{vr.l, vr.t, vr.r, vr.t + t}
			case 1:
				r = rect{vr.l, vr.b - t, vr.r, vr.b}
			case 2:
				r = rect{vr.l, vr.t + t, vr.l + t, vr.b - t}
			default:
				r = rect{vr.r - t, vr.t + t, vr.r, vr.b - t}
			}
			s.setColor(it, parseColor(col))
			s.place(it, r)
		}
		s.slotID[i] = v.ID
		s.slotCol[i] = col
		s.shown[i] = ok
		if !ok {
			s.hideFx(i)
		}
		s.updateBadge(i, v, ok, vr, col)
		s.updateArrow(i, ok, col, v.HWND)
	}
	if active {
		s.arm(tickActive)
	} else {
		s.arm(tickIdle)
	}
}

// ---------------------------------------------------------------- status badge

func (s *state) updateBadge(slot int, v JobView, show bool, win rect, col string) {
	it := s.badges[slot]
	if !show {
		if it != nil {
			s.hide(it)
		}
		return
	}
	if it == nil {
		it = s.newItem(0x00221a0f)
		it.badge = true
		s.badges[slot] = it
	}
	w, h := int32(s.px(badgeW)), int32(s.px(badgeH))
	if v.State == "waiting_window" { // longer text: a wider badge
		w = int32(s.px(badgeWaitW))
	}
	// The window region clips the badge; it must match the placed size exactly (on creation and on width changes).
	if it.rw != w || it.rh != h {
		rg, _, _ := pCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), uintptr(h), uintptr(h))
		pSetWindowRgn.Call(it.hwnd, rg, 1)
		it.rw, it.rh = w, h
	}
	text := v.Name + " · พร้อม รอรอบถัดไป · ยังไม่ได้ทำ"
	if !v.LastClick.IsZero() {
		text = v.Name + " · " + v.LastAct + "แล้ว ✓ · " + v.LastClick.Format("15:04:05") + " · รวม " + itoa(v.Clicks)
	}
	if v.State == "waiting_window" {
		text = v.Name + " · รอ: " + v.Reason
	}
	dot := parseColor(col)
	if text != it.text || dot != it.dot {
		it.text, it.dot = text, dot
		pInvalidateRect.Call(it.hwnd, 0, 0)
	}
	x := (win.l+win.r)/2 - w/2
	y := win.b - h - int32(s.px(badgeGap))
	s.place(it, rect{x, y, x + w, y + h})
}

func (s *state) px(v float64) int { return int(math.Round(v * s.scale)) }

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for ; v > 0; v /= 10 {
		i--
		b[i] = byte('0' + v%10)
	}
	return string(b[i:])
}

func (s *state) paintBadge(it *item) {
	var ps paintStruct
	hdc, _, _ := pBeginPaint.Call(it.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(it.hwnd, uintptr(unsafe.Pointer(&ps)))
	var rc rect
	pGetClientRect.Call(it.hwnd, uintptr(unsafe.Pointer(&rc)))
	w, h := int(rc.r), int(rc.b)
	mem, _, _ := pCreateCompatibleDC.Call(hdc)
	bmp, _, _ := pCreateCompatibleBmp.Call(hdc, uintptr(w), uintptr(h))
	old, _, _ := pSelectObject.Call(mem, bmp)
	defer func() {
		pSelectObject.Call(mem, old)
		pDeleteObject.Call(bmp)
		pDeleteDC.Call(mem)
	}()
	pSetBkMode.Call(mem, transparentBk)
	pFillRect.Call(mem, uintptr(unsafe.Pointer(&rc)), it.brush) // dark pill background
	dotBrush, _, _ := pCreateSolidBrush.Call(uintptr(it.dot))
	pSelectObject.Call(mem, dotBrush)
	nul, _, _ := pGetStockObject.Call(nullPen)
	pSelectObject.Call(mem, nul)
	r, cy := s.px(6), h/2
	pEllipse.Call(mem, uintptr(s.px(16)-r), uintptr(cy-r), uintptr(s.px(16)+r), uintptr(cy+r))
	pDeleteObject.Call(dotBrush)
	u, _ := syscall.UTF16PtrFromString(it.text)
	pSelectObject.Call(mem, s.font)
	pSetTextColor.Call(mem, 0x00ffffff)
	text := rect{int32(s.px(30)), 0, int32(w - s.px(12)), int32(h)}
	pDrawTextW.Call(mem, uintptr(unsafe.Pointer(u)), ^uintptr(0), uintptr(unsafe.Pointer(&text)), dtVCent|dtSingle|dtEndEllipsis)
	pBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), mem, 0, 0, 0x00CC0020)
}

// ---------------------------------------------------------------- the bot's own cursor

// Arrow outline (tip at 0,0) in px at 100% scale.
var arrowPts = [][2]float64{{0, 0}, {0, 22}, {5, 17}, {9, 26}, {13, 24}, {9, 16}, {16, 16}}

// The arrow is drawn larger than a normal cursor (1.7x) so it is easy to spot on a big screen.
func (s *state) ak() float64 { return s.scale * 1.7 }

func (s *state) arrowSize() (int, int) {
	return int(math.Round(17 * s.ak())), int(math.Round(27 * s.ak()))
}

func (s *state) newArrow(color uint32) *item {
	it := s.newItem(0x00221a0f) // dark outline colour is the window brush
	it.arrow, it.dot = true, color
	w, h := s.arrowSize()
	pts := make([]point, len(arrowPts))
	for i, p := range arrowPts {
		pts[i] = point{int32(math.Round(p[0] * s.ak())), int32(math.Round(p[1] * s.ak()))}
	}
	rg, _, _ := pCreatePolygonRgn.Call(uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)), 1 /*ALTERNATE*/)
	pSetWindowRgn.Call(it.hwnd, rg, 1)
	pSetWindowPos.Call(it.hwnd, hwndTopmost, 0, 0, uintptr(w), uintptr(h), swpNoActivate)
	return it
}

func (s *state) updateArrow(slot int, show bool, col string, game uintptr) {
	it := s.arrows[slot]
	if !show {
		if it != nil {
			s.hide(it)
		}
		return
	}
	s.o.mu.Lock()
	pos, ok := s.o.bot[s.slotID[slot]]
	s.o.mu.Unlock()
	// hide while the bot has not tapped yet, or when something else is on top of that point (the game was covered /
	// moved): an arrow floating over another program would be wrong
	if !ok || winapi.RootWindowAt(pos[0], pos[1]) != game {
		if it != nil {
			s.hide(it)
		}
		return
	}
	if it == nil {
		it = s.newArrow(parseColor(col))
		s.arrows[slot] = it
	}
	if !it.flashAt.IsZero() && time.Since(it.flashAt) >= 400*time.Millisecond {
		it.flashAt = time.Time{}
		pInvalidateRect.Call(it.hwnd, 0, 0)
	}
	if c := parseColor(col); c != it.dot {
		it.dot = c
		pInvalidateRect.Call(it.hwnd, 0, 0)
	}
	w, h := s.arrowSize()
	s.place(it, rect{int32(pos[0]), int32(pos[1]), int32(pos[0] + w), int32(pos[1] + h)})
}

// moveArrows follows SetBot between ticks (no job lookups: only already-visible arrows move).
func (s *state) moveArrows() {
	s.o.mu.Lock()
	defer s.o.mu.Unlock()
	w, h := s.arrowSize()
	for i := range s.arrows { // click ring: shown even before the arrow exists (the very first click)
		if at, ok := s.o.ringAt[s.slotID[i]]; ok && s.slotID[i] != "" && time.Since(at) < 100*time.Millisecond {
			if pos, ok := s.o.bot[s.slotID[i]]; ok && s.shown[i] {
				s.showRing(i, pos[0], pos[1])
			}
		}
	}
	for i, it := range s.arrows {
		if it == nil || !it.visible {
			continue
		}
		if pos, ok := s.o.bot[s.slotID[i]]; ok {
			s.place(it, rect{int32(pos[0]), int32(pos[1]), int32(pos[0] + w), int32(pos[1] + h)})
			it.flashAt = time.Now() // click confirmation: white for ~0.4 s
			pInvalidateRect.Call(it.hwnd, 0, 0)
		}
	}
}

func (s *state) paintArrow(it *item) {
	var ps paintStruct
	hdc, _, _ := pBeginPaint.Call(it.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(it.hwnd, uintptr(unsafe.Pointer(&ps)))
	var rc rect
	pGetClientRect.Call(it.hwnd, uintptr(unsafe.Pointer(&rc)))
	pFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), it.brush) // dark outline
	// inner arrow, shrunk toward its middle, in the job colour
	cx, cy := 5.5, 14.0
	pts := make([]point, len(arrowPts))
	for i, p := range arrowPts {
		pts[i] = point{int32(math.Round((cx + (p[0]-cx)*0.66) * s.ak())), int32(math.Round((cy + (p[1]-cy)*0.66 + 1.5) * s.ak()))}
	}
	fill := it.dot
	if !it.flashAt.IsZero() && time.Since(it.flashAt) < 400*time.Millisecond {
		fill = 0x00ffffff
	}
	b, _, _ := pCreateSolidBrush.Call(uintptr(fill))
	pSelectObject.Call(hdc, b)
	nul, _, _ := pGetStockObject.Call(nullPen)
	pSelectObject.Call(hdc, nul)
	pPolygon.Call(hdc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	pDeleteObject.Call(b)
}

// ---------------------------------------------------------------- click ring and drag trail (event driven, no loops)

func (s *state) showRing(slot, x, y int) {
	it := s.rings[slot]
	if it == nil {
		it = s.newItem(0)
		s.rings[slot] = it
		d := s.px(46)
		outer, _, _ := pCreateEllipticRgn.Call(0, 0, uintptr(d), uintptr(d))
		inner, _, _ := pCreateEllipticRgn.Call(uintptr(s.px(7)), uintptr(s.px(7)), uintptr(d-s.px(7)), uintptr(d-s.px(7)))
		pCombineRgn.Call(outer, outer, inner, 4 /*RGN_DIFF*/)
		pDeleteObject.Call(inner)
		pSetWindowRgn.Call(it.hwnd, outer, 1)
	}
	d := s.px(46)
	s.setColor(it, parseColor(s.slotCol[slot]))
	s.place(it, rect{int32(x - d/2), int32(y - d/2), int32(x - d/2 + d), int32(y - d/2 + d)})
	pSetTimer.Call(s.owner, 2, ringMs, 0)
}

func (s *state) updateDrags() {
	s.o.mu.Lock()
	defer s.o.mu.Unlock()
	for slot := 0; slot < maxFrames; slot++ {
		d, ok := s.o.drag[s.slotID[slot]]
		if !ok || s.slotID[slot] == "" {
			continue
		}
		it := s.lines[slot]
		if it == nil {
			it = s.newItem(0)
			s.lines[slot] = it
		}
		s.setColor(it, parseColor(s.slotCol[slot]))
		pad := s.px(8)
		minx, miny := min(d.x0, d.x1)-pad, min(d.y0, d.y1)-pad
		w, h := abs(d.x1-d.x0)+2*pad, abs(d.y1-d.y0)+2*pad
		dx, dy := float64(d.x1-d.x0), float64(d.y1-d.y0)
		l := math.Hypot(dx, dy)
		if l < 1 {
			l = 1
		}
		hw := 3 * s.scale
		nx, ny := -dy/l*hw, dx/l*hw
		pts := [4]point{
			{int32(math.Round(float64(d.x0-minx) + nx)), int32(math.Round(float64(d.y0-miny) + ny))},
			{int32(math.Round(float64(d.x1-minx) + nx)), int32(math.Round(float64(d.y1-miny) + ny))},
			{int32(math.Round(float64(d.x1-minx) - nx)), int32(math.Round(float64(d.y1-miny) - ny))},
			{int32(math.Round(float64(d.x0-minx) - nx)), int32(math.Round(float64(d.y0-miny) - ny))},
		}
		rg, _, _ := pCreatePolygonRgn.Call(uintptr(unsafe.Pointer(&pts[0])), 4, 1)
		pSetWindowRgn.Call(it.hwnd, rg, 1)
		pSetWindowPos.Call(it.hwnd, hwndTopmost, uintptr(minx), uintptr(miny), uintptr(w), uintptr(h), swpNoActivate|swpShowWindow)
		it.r, it.visible = rect{int32(minx), int32(miny), int32(minx + w), int32(miny + h)}, true
		if d.done {
			pSetTimer.Call(s.owner, 2, ringMs, 0)
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// hideFx hides the ring and the trail of one slot.
func (s *state) hideFx(slot int) {
	if it := s.rings[slot]; it != nil {
		s.hide(it)
	}
	if it := s.lines[slot]; it != nil {
		s.hide(it)
	}
}

// expire runs 450 ms after a click ring or a finished drag: both disappear.
func (s *state) expire() {
	s.o.mu.Lock()
	for i := range s.lines {
		if d, ok := s.o.drag[s.slotID[i]]; ok && d.done {
			delete(s.o.drag, s.slotID[i])
		}
	}
	s.o.mu.Unlock()
	for i := 0; i < maxFrames; i++ {
		if it := s.rings[i]; it != nil {
			s.hide(it)
		}
		if it := s.lines[i]; it != nil {
			s.o.mu.Lock()
			_, active := s.o.drag[s.slotID[i]]
			s.o.mu.Unlock()
			if !active {
				s.hide(it)
			}
		}
	}
}

// ensureKnown runs a full tick when the bot reports a job the overlay has not seen yet (the very first click can arrive
// before the first 2 Hz tick), so that its colour / window are known before anything is drawn.
func (s *state) ensureKnown() {
	s.o.mu.Lock()
	missing := false
	for id := range s.o.bot {
		found := false
		for _, k := range s.slotID {
			if k == id {
				found = true
			}
		}
		if !found {
			missing = true
		}
	}
	s.o.mu.Unlock()
	if missing {
		s.tick()
	}
}
