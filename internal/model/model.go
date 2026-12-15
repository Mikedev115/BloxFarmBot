// Package model holds the data the whole app shares: steps, plans, targets, jobs, settings.
// Pure data + validation (Thai messages for the UI). No OS access, no I/O.
package model

import (
	"fmt"
	"strings"
)

const (
	MaxJobs = 4

	SpaceWindow = "window" // click coordinates are relative to the target window's client area
	SpaceScreen = "screen" // click coordinates are virtual-desktop pixels
)

var (
	StepKinds = []string{"click", "key", "hold", "wait", "scroll", "drag"}
	Buttons   = []string{"left", "right", "middle"}
)

// ---------------------------------------------------------------- keys

var namedVK = map[string]int{
	"space": 0x20, "enter": 0x0D, "esc": 0x1B, "tab": 0x09, "shift": 0x10, "ctrl": 0x11, "alt": 0x12,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28,
}

// KeyToVK maps 'a' -> 0x41, '5' -> 0x35, 'f3' -> 0x72, 'space' -> 0x20. ok=false if unknown.
func KeyToVK(name string) (vk int, ok bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	if v, found := namedVK[n]; found {
		return v, true
	}
	if len(n) == 1 {
		c := n[0]
		if c >= 'a' && c <= 'z' {
			return int(c - 'a' + 'A'), true
		}
		if c >= '0' && c <= '9' {
			return int(c), true
		}
	}
	if len(n) >= 2 && n[0] == 'f' {
		var num int
		if _, err := fmt.Sscanf(n[1:], "%d", &num); err == nil && fmt.Sprint(num) == n[1:] && num >= 1 && num <= 12 {
			return 0x70 + num - 1, true
		}
	}
	return 0, false
}

func isFKey(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if _, ok := KeyToVK(n); !ok {
		return false
	}
	return strings.HasPrefix(n, "f")
}

// ---------------------------------------------------------------- hotkey combo

// Combo is a parsed hotkey: zero or more modifiers plus one base key.
type Combo struct {
	VK               int
	Ctrl, Alt, Shift bool
}

// ParseHotkey parses forms like "ctrl+1", "Ctrl+Shift+A", "f8", "alt+left".
func ParseHotkey(s string) (Combo, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return Combo{}, false
	}
	var c Combo
	base := 0
	for _, tok := range strings.Split(s, "+") {
		tok = strings.TrimSpace(tok)
		switch tok {
		case "":
			return Combo{}, false
		case "ctrl":
			if c.Ctrl {
				return Combo{}, false
			}
			c.Ctrl = true
		case "alt":
			if c.Alt {
				return Combo{}, false
			}
			c.Alt = true
		case "shift":
			if c.Shift {
				return Combo{}, false
			}
			c.Shift = true
		default:
			vk, ok := KeyToVK(tok)
			if !ok {
				return Combo{}, false
			}
			base++
			if base > 1 {
				return Combo{}, false
			}
			c.VK = vk
		}
	}
	if base != 1 {
		return Combo{}, false
	}
	return c, true
}

// vkName is the canonical lowercase token for a base VK.
func vkName(vk int) string {
	switch {
	case vk >= 0x41 && vk <= 0x5A:
		return string(rune('a' + vk - 0x41))
	case vk >= 0x30 && vk <= 0x39:
		return string(rune('0' + vk - 0x30))
	case vk >= 0x70 && vk <= 0x7B:
		return fmt.Sprintf("f%d", vk-0x70+1)
	}
	switch vk {
	case 0x20:
		return "space"
	case 0x0D:
		return "enter"
	case 0x1B:
		return "esc"
	case 0x09:
		return "tab"
	case 0x25:
		return "left"
	case 0x26:
		return "up"
	case 0x27:
		return "right"
	case 0x28:
		return "down"
	}
	return ""
}

// String renders the canonical lowercase form: ctrl, alt, shift, then the base key.
func (c Combo) String() string {
	base := vkName(c.VK)
	if base == "" {
		return ""
	}
	var parts []string
	if c.Ctrl {
		parts = append(parts, "ctrl")
	}
	if c.Alt {
		parts = append(parts, "alt")
	}
	if c.Shift {
		parts = append(parts, "shift")
	}
	parts = append(parts, base)
	return strings.Join(parts, "+")
}

// NormalizeHotkey returns the canonical form; "" stays "" and is valid (no hotkey).
func NormalizeHotkey(s string) (string, bool) {
	if s == "" {
		return "", true
	}
	c, ok := ParseHotkey(s)
	if !ok {
		return "", false
	}
	return c.String(), true
}

// ValidHotkey requires a modifier or a lone F1–F12 key, so ordinary typing cannot trigger a job.
func ValidHotkey(s string) bool {
	c, ok := ParseHotkey(s)
	if !ok {
		return false
	}
	if c.Ctrl || c.Alt || c.Shift {
		return true
	}
	return c.VK >= 0x70 && c.VK <= 0x7B
}

// ---------------------------------------------------------------- step

type Step struct {
	Kind   string `json:"kind"`
	X      *int   `json:"x,omitempty"` // click target; nil = wherever the cursor is
	Y      *int   `json:"y,omitempty"`
	Button string `json:"button,omitempty"`
	Key    string `json:"key,omitempty"`   // key / hold
	Ms     int    `json:"ms,omitempty"`    // hold / wait duration
	Steps  int    `json:"steps,omitempty"` // scroll notches, negative = down
	// drag: from (X,Y) to (X2,Y2) over Ms milliseconds (default 400). scroll: (X,Y) is where the wheel is aimed
	// (nil = middle of the target window).
	X2 *int `json:"x2,omitempty"`
	Y2 *int `json:"y2,omitempty"`
}

// DragMs is the drag duration, 400 ms when unset.
func (s Step) DragMs() int {
	if s.Ms <= 0 {
		return 400
	}
	return s.Ms
}

func Ptr(v int) *int { return &v }

func (s Step) ButtonOrLeft() string {
	if s.Button == "" {
		return "left"
	}
	return s.Button
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (s Step) Validate(label string) []string {
	if !contains(StepKinds, s.Kind) {
		return []string{fmt.Sprintf("%s: ชนิดท่าไม่รู้จัก (%s)", label, s.Kind)}
	}
	var errs []string
	switch s.Kind {
	case "click":
		if (s.X == nil) != (s.Y == nil) {
			errs = append(errs, label+": ต้องใส่ทั้ง x และ y หรือเว้นว่างทั้งคู่")
		}
		if !contains(Buttons, s.ButtonOrLeft()) {
			errs = append(errs, label+": ปุ่มเมาส์ต้องเป็น left / right / middle")
		}
	case "scroll":
		if (s.X == nil) != (s.Y == nil) {
			errs = append(errs, label+": ต้องใส่ทั้ง x และ y หรือเว้นว่างทั้งคู่ (ว่าง = กลางหน้าต่าง)")
		}
	case "drag":
		if s.X == nil || s.Y == nil || s.X2 == nil || s.Y2 == nil {
			errs = append(errs, label+": ลากต้องมีจุดเริ่มและจุดจบ (x, y → x2, y2)")
		}
		if s.Button != "" && s.Button != "left" && s.Button != "right" {
			errs = append(errs, label+": ลากได้ด้วยปุ่มซ้ายหรือขวา")
		}
		if ms := s.DragMs(); ms < 50 || ms > 60000 {
			errs = append(errs, label+": เวลาลากต้องอยู่ระหว่าง 50–60000 ms")
		}
	case "key", "hold":
		if _, ok := KeyToVK(s.Key); !ok {
			errs = append(errs, fmt.Sprintf("%s: ไม่รู้จักปุ่ม '%s'", label, s.Key))
		}
	}
	if (s.Kind == "hold" || s.Kind == "wait") && (s.Ms < 1 || s.Ms > 600000) {
		errs = append(errs, label+": เวลาต้องอยู่ระหว่าง 1–600000 ms")
	}
	if s.Kind == "scroll" && (s.Steps == 0 || s.Steps > 50 || s.Steps < -50) {
		errs = append(errs, label+": จำนวนขั้นล้อต้องไม่ใช่ 0 และไม่เกิน ±50")
	}
	return errs
}

func (s Step) Describe() string {
	switch s.Kind {
	case "click":
		thai := map[string]string{"left": "ซ้าย", "right": "ขวา", "middle": "กลาง"}[s.ButtonOrLeft()]
		if s.X != nil && s.Y != nil {
			return fmt.Sprintf("คลิก%s (%d,%d)", thai, *s.X, *s.Y)
		}
		return "คลิก" + thai + " ตำแหน่งปัจจุบัน"
	case "key":
		return "กด " + s.Key
	case "hold":
		return fmt.Sprintf("กดค้าง %s %d ms", s.Key, s.Ms)
	case "wait":
		return fmt.Sprintf("พัก %d ms", s.Ms)
	case "scroll":
		return fmt.Sprintf("เลื่อนล้อ %+d", s.Steps)
	case "drag":
		if s.X != nil && s.Y != nil && s.X2 != nil && s.Y2 != nil {
			return fmt.Sprintf("ลาก (%d,%d) → (%d,%d) %d ms", *s.X, *s.Y, *s.X2, *s.Y2, s.DragMs())
		}
		return "ลาก"
	}
	return s.Kind
}

// ---------------------------------------------------------------- plan

type Plan struct {
	Steps         []Step `json:"steps"`
	IntervalMs    int    `json:"intervalMs"`    // time between round starts (or between bursts)
	BurstCount    int    `json:"burstCount"`    // rounds fired back-to-back before waiting IntervalMs
	BurstGapMs    int    `json:"burstGapMs"`    // gap between rounds inside a burst
	JitterPct     int    `json:"jitterPct"`     // +-% random on every delay
	PausesEnabled bool   `json:"pausesEnabled"` // occasional short / long breaks
	ShortEvery    [2]int `json:"shortEvery"`    // rounds between short pauses
	ShortMs       [2]int `json:"shortMs"`
	LongEvery     [2]int `json:"longEvery"` // rounds between long pauses
	LongS         [2]int `json:"longS"`
}

func DefaultPlan() Plan {
	return Plan{
		Steps:      []Step{{Kind: "click", Button: "left"}},
		IntervalMs: 100, BurstCount: 1,
		ShortEvery: [2]int{2, 4}, ShortMs: [2]int{150, 500},
		LongEvery: [2]int{25, 40}, LongS: [2]int{2, 5},
	}
}

func (p Plan) HasHold() bool {
	for _, s := range p.Steps {
		if s.Kind == "hold" {
			return true
		}
	}
	return false
}

// HasKeyboard: key / hold / scroll steps go through the shared keyboard and wheel, which only reach the foreground window.
func (p Plan) HasKeyboard() bool {
	for _, s := range p.Steps {
		if s.Kind == "key" || s.Kind == "hold" || s.Kind == "scroll" {
			return true
		}
	}
	return false
}

func (p Plan) ClicksPerRound() int {
	n := 0
	for _, s := range p.Steps {
		if s.Kind == "click" {
			n++
		}
	}
	return n
}

// TargetRate is the clicks/second the plan aims for (ignoring human timing, pauses and focus switching).
func (p Plan) TargetRate() float64 {
	cycle := p.IntervalMs + (p.BurstCount-1)*p.BurstGapMs
	if cycle <= 0 {
		return 0
	}
	return float64(p.ClicksPerRound()*p.BurstCount) * 1000 / float64(cycle)
}

func (p Plan) Validate() []string {
	var errs []string
	if len(p.Steps) == 0 {
		errs = append(errs, "ยังไม่มีท่าในลำดับ — เพิ่มอย่างน้อย 1 ท่า")
	}
	for i, s := range p.Steps {
		errs = append(errs, s.Validate(fmt.Sprintf("ท่าที่ %d", i+1))...)
	}
	if p.IntervalMs < 1 || p.IntervalMs > 3_600_000 {
		errs = append(errs, "ช่วงห่างต้องอยู่ระหว่าง 1–3600000 ms")
	}
	if p.BurstCount < 1 || p.BurstCount > 1000 {
		errs = append(errs, "จำนวนรัวต่อชุดต้องอยู่ระหว่าง 1–1000")
	}
	if p.BurstGapMs < 0 || p.BurstGapMs > 60_000 {
		errs = append(errs, "ช่องว่างระหว่างรัวต้องอยู่ระหว่าง 0–60000 ms")
	}
	if p.JitterPct < 0 || p.JitterPct > 100 {
		errs = append(errs, "ความสุ่ม (jitter) ต้องอยู่ระหว่าง 0–100%")
	}
	for _, r := range []struct {
		name string
		v    [2]int
	}{{"พักสั้น: ทุกกี่รอบ", p.ShortEvery}, {"พักสั้น: ระยะเวลา", p.ShortMs},
		{"พักยาว: ทุกกี่รอบ", p.LongEvery}, {"พักยาว: ระยะเวลา", p.LongS}} {
		if r.v[0] < 1 || r.v[1] < r.v[0] {
			errs = append(errs, r.name+": ช่วงไม่ถูกต้อง (ต่ำ ≤ สูง และ ≥ 1)")
		}
	}
	return errs
}

// ---------------------------------------------------------------- target

// Target says which program a job works on. It is resolved to a live window at run time.
type Target struct {
	Program string `json:"program"`           // executable name, e.g. "notepad.exe" (case-insensitive)
	Title   string `json:"title"`             // window title contains (case-insensitive)
	Monitor *int   `json:"monitor,omitempty"` // only a window on this monitor (tells two copies apart)
	// ADB is an Android emulator / device serial (e.g. "127.0.0.1:5555", "emulator-5554"). When set the job drives that
	// device through adb with its own touches: no window, no mouse, no focus. Coordinates are device pixels.
	ADB string `json:"adb,omitempty"`
}

func (t Target) Empty() bool {
	return strings.TrimSpace(t.Program) == "" && strings.TrimSpace(t.Title) == "" && strings.TrimSpace(t.ADB) == ""
}

func (t Target) Matches(program, title string) bool {
	if t.Empty() {
		return false
	}
	if p := strings.TrimSpace(t.Program); p != "" && !strings.EqualFold(p, program) {
		return false
	}
	if tt := strings.TrimSpace(t.Title); tt != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(tt)) {
		return false
	}
	return true
}

func (t Target) String() string {
	switch {
	case t.ADB != "":
		return "Android " + t.ADB
	case t.Empty():
		return "(ยังไม่เลือก)"
	case t.Program != "" && t.Title != "":
		return fmt.Sprintf("%s — “%s”", t.Program, t.Title)
	case t.Program != "":
		return t.Program
	}
	return "“" + t.Title + "”"
}

// ---------------------------------------------------------------- job

type Job struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	Target    Target `json:"target"`
	Unguarded bool   `json:"unguarded"` // send to whatever window is in front (single-job use only)
	// Pointer: "" / "touch" = the bot taps with its own synthetic touch contact (the user's mouse is never moved);
	// "mouse" = the old behaviour, moving the real cursor. Unguarded jobs always use the mouse.
	Pointer   string  `json:"pointer,omitempty"`
	Space     string  `json:"space"`
	Plan      Plan    `json:"plan"`
	Humanness float64 `json:"humanness"`
	Speed     float64 `json:"speed"`
	Color     string  `json:"color"`
	Hotkey    string  `json:"hotkey,omitempty"`
	Trigger   string  `json:"trigger,omitempty"`
}

const (
	PointerTouch = "touch"
	PointerMouse = "mouse"
)

const (
	TriggerGlobal = "global"
	TriggerHotkey = "hotkey"
	TriggerOnce   = "once"
)

// UsesTouch reports whether clicks go out as touch taps (the user's own mouse stays untouched).
func (j Job) UsesTouch() bool { return j.Pointer != PointerMouse && !j.Unguarded && j.Target.ADB == "" }

// UsesADB: the job drives an Android emulator through adb (its own touches; the PC mouse and focus are not used).
func (j Job) UsesADB() bool { return strings.TrimSpace(j.Target.ADB) != "" }

// TriggerValue returns the effective trigger mode; an empty old-file value means the legacy global start button.
func (j Job) TriggerValue() string {
	if j.Trigger == "" {
		return TriggerGlobal
	}
	return j.Trigger
}

func DefaultJob(id, name, color string) Job {
	return Job{ID: id, Name: name, Enabled: true, Space: SpaceWindow, Plan: DefaultPlan(),
		Humanness: 1, Speed: 1, Color: color}
}

// Normalize enforces: a job that targets a program always uses window-relative coordinates (so moving or resizing the
// game window can never leave the click points outside it). Only the "any window" mode uses screen pixels. Reports
// whether it changed anything (an old job saved in screen space).
func (j *Job) Normalize() bool {
	changed := false
	if j.UsesADB() {
		j.Unguarded = false
	}
	if !j.Unguarded && j.Space != SpaceWindow {
		j.Space = SpaceWindow
		changed = true
	}
	if j.Hotkey != "" {
		if hk, ok := NormalizeHotkey(j.Hotkey); ok && hk != j.Hotkey {
			j.Hotkey = hk
			changed = true
		}
	}
	return changed
}

func (j Job) Validate() []string {
	var errs []string
	label := j.Name
	if strings.TrimSpace(label) == "" {
		label = j.ID
	}
	add := func(msg string) { errs = append(errs, label+": "+msg) }
	if j.Target.Empty() && !j.Unguarded {
		add("เลือกโปรแกรมเป้าหมายก่อน (หรือเลือก “ไม่จำกัดหน้าต่าง”)")
	}
	if j.Space != SpaceWindow && j.Space != SpaceScreen {
		add("ระบบพิกัดต้องเป็น window หรือ screen")
	}
	if j.Speed < 0.5 || j.Speed > 3.0 {
		add("ความเร็วต้องอยู่ระหว่าง 0.5–3.0")
	}
	if j.Humanness < 0 || j.Humanness > 1 {
		add("ความเป็นคนต้องอยู่ระหว่าง 0–1")
	}
	if t := j.Trigger; t != "" && t != TriggerGlobal && t != TriggerHotkey && t != TriggerOnce {
		add(fmt.Sprintf("โหมดการทำงานไม่รู้จัก (%s) — ใช้ global / hotkey / once", t))
	}
	if j.Hotkey != "" && !ValidHotkey(j.Hotkey) {
		add("ปุ่มลัดไม่ถูกต้อง — ใช้เช่น ctrl+1, shift+f2 (ปุ่มเดี่ยวต้องเป็น F1–F12)")
	}
	if (j.Trigger == TriggerHotkey || j.Trigger == TriggerOnce) && j.Hotkey == "" {
		add("โหมดปุ่มลัดต้องตั้งปุ่มลัดของงานนี้ก่อน")
	}
	if (j.Trigger == TriggerGlobal || j.Trigger == "") && j.Hotkey != "" {
		add("โหมดเริ่มพร้อมปุ่มเริ่มทั้งหมดใช้ปุ่มลัดไม่ได้ — เปลี่ยนโหมดเป็น “กด = เปิด/ปิดงานนี้” หรือล้างปุ่มลัด")
	}
	for _, e := range j.Plan.Validate() {
		add(e)
	}
	if j.UsesADB() {
		for i, st := range j.Plan.Steps {
			switch st.Kind {
			case "click":
				if st.X == nil || st.Y == nil {
					add(fmt.Sprintf("ท่าที่ %d: คลิกต้องมีจุด (พิกัดเป็นพิกเซลของหน้าจอ Android)", i+1))
				}
			case "hold":
				add(fmt.Sprintf("ท่าที่ %d: “กดค้าง” ใช้กับ Android ไม่ได้ (ใช้ท่าลากแทน)", i+1))
			case "key":
				if _, ok := AndroidKey(st.Key); !ok {
					add(fmt.Sprintf("ท่าที่ %d: ปุ่ม “%s” ใช้กับ Android ไม่ได้ (รองรับ a–z, 0–9, space, enter, esc=back, ลูกศร)", i+1, st.Key))
				}
			}
		}
	}
	if j.UsesTouch() {
		for i, st := range j.Plan.Steps {
			if st.Kind == "click" && (st.X == nil || st.Y == nil) {
				add(fmt.Sprintf("ท่าที่ %d: คลิกต้องมีจุด (บอทใช้เมาส์ของตัวเอง จึงไม่มี “ตำแหน่งเมาส์ปัจจุบัน”) — คลิกบนภาพเพื่อวางจุด", i+1))
			}
		}
	}
	return errs
}

// ---------------------------------------------------------------- settings

type Settings struct {
	Jobs           []Job  `json:"jobs"`
	HotkeyToggle   string `json:"hotkeyToggle"`
	HotkeyExit     string `json:"hotkeyExit"`
	HotkeyPick     string `json:"hotkeyPick"`
	OverlayHUD     bool   `json:"overlayHud"`
	Theme          string `json:"theme"` // "dark" | "light" | "auto"
	WindowGeometry string `json:"windowGeometry,omitempty"`
	AdbPath        string `json:"adbPath,omitempty"` // adb.exe of the Android emulator ("" = find it)
}

// JobColors: Midnight Fern-friendly accents (sage, sea, sand, clay) — distinct enough to tell jobs apart on screen.
var JobColors = []string{"#8FB8AE", "#6EC9D8", "#E6C887", "#E0A7A0"}

func DefaultSettings() Settings {
	return Settings{
		Jobs:         []Job{DefaultJob("job1", "งานที่ 1", JobColors[0])},
		HotkeyToggle: "f8", HotkeyExit: "f9", HotkeyPick: "f7",
		OverlayHUD: true, Theme: "dark",
	}
}

func (s Settings) EnabledJobs() []Job {
	var out []Job
	for _, j := range s.Jobs {
		if j.Enabled {
			out = append(out, j)
		}
	}
	return out
}

func jobLabel(j Job) string {
	label := j.Name
	if strings.TrimSpace(label) == "" {
		label = j.ID
	}
	return label
}

// ValidateJobs checks every enabled job plus the rules that only matter when several run together:
// one mouse and one keyboard focus are shared, so a held key or an "any window" job cannot coexist with others.
func ValidateJobs(jobs []Job) []string {
	var errs []string
	if len(jobs) > MaxJobs {
		errs = append(errs, fmt.Sprintf("มี job ได้ไม่เกิน %d งาน", MaxJobs))
	}
	seen := map[string]bool{}
	var enabled []Job
	for _, j := range jobs {
		if j.ID == "" || seen[j.ID] {
			errs = append(errs, "รหัส job ซ้ำหรือว่าง")
		}
		seen[j.ID] = true
		if j.Enabled {
			enabled = append(enabled, j)
			errs = append(errs, j.Validate()...)
		}
	}
	if len(enabled) > 1 {
		for _, j := range enabled {
			if j.Plan.HasHold() {
				errs = append(errs, j.Name+": ท่า “กดค้าง” ใช้ได้เฉพาะตอนเปิดงานเดียว (คีย์บอร์ดมีชุดเดียว สลับโปรแกรมแล้วปุ่มจะค้าง)")
			}
			if j.Unguarded {
				errs = append(errs, j.Name+": “ไม่จำกัดหน้าต่าง” ใช้ได้เฉพาะตอนเปิดงานเดียว")
			}
		}
	}
	firstByKey := map[string]string{}
	for _, j := range jobs {
		hk, ok := NormalizeHotkey(j.Hotkey)
		if !ok || hk == "" {
			continue
		}
		label := jobLabel(j)
		if first, dup := firstByKey[hk]; dup {
			errs = append(errs, fmt.Sprintf("ปุ่มลัด %s ถูกใช้ซ้ำ (%s, %s)", hk, first, label))
			continue
		}
		firstByKey[hk] = label
	}
	return errs
}

func (s Settings) Validate() []string {
	errs := ValidateJobs(s.Jobs)
	keys := []string{s.HotkeyToggle, s.HotkeyExit, s.HotkeyPick}
	uniq, bad := map[string]bool{}, false
	var globals []string
	for _, k := range keys {
		if k == "" || !ValidHotkey(k) {
			bad = true
			continue
		}
		c, ok := NormalizeHotkey(k)
		if !ok {
			bad = true
			continue
		}
		globals = append(globals, c)
		uniq[c] = true
	}
	if bad {
		errs = append(errs, "ปุ่มลัดต้องเป็น F1–F12 หรือคีย์ผสมที่มี Ctrl/Alt/Shift (เช่น ctrl+1)")
	} else if len(uniq) != 3 {
		errs = append(errs, "ปุ่มลัดทั้งสามต้องไม่ซ้ำกัน")
	}
	seenClash := map[string]bool{}
	for _, g := range globals {
		for _, j := range s.Jobs {
			hk, ok := NormalizeHotkey(j.Hotkey)
			if !ok || hk == "" || hk != g {
				continue
			}
			msg := fmt.Sprintf("ปุ่มลัด %s ซ้ำกับ%s", g, jobLabel(j))
			if !seenClash[msg] {
				seenClash[msg] = true
				errs = append(errs, msg)
			}
		}
	}
	return errs
}

// AndroidKey maps a key name to an Android KEYCODE for `input keyevent`.
func AndroidKey(name string) (int, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	switch {
	case len(n) == 1 && n[0] >= 'a' && n[0] <= 'z':
		return 29 + int(n[0]-'a'), true // KEYCODE_A = 29
	case len(n) == 1 && n[0] >= '0' && n[0] <= '9':
		return 7 + int(n[0]-'0'), true // KEYCODE_0 = 7
	}
	switch n {
	case "space":
		return 62, true
	case "enter", "return":
		return 66, true
	case "esc", "escape", "back":
		return 4, true
	case "up":
		return 19, true
	case "down":
		return 20, true
	case "left":
		return 21, true
	case "right":
		return 22, true
	case "tab":
		return 61, true
	}
	return 0, false
}
