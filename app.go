package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"bloxfarmbot/internal/adb"
	"bloxfarmbot/internal/config"
	"bloxfarmbot/internal/engine"
	"bloxfarmbot/internal/model"
	"bloxfarmbot/internal/overlay"
	"bloxfarmbot/internal/tray"
	"bloxfarmbot/internal/update"
	"bloxfarmbot/internal/winapi"
)

// appVersion is the running build's version; keep it in sync with wails.json productVersion.
const appVersion = "2.2.0"

// App is the Go side of the UI. Every exported method is callable from JavaScript (window.go.main.App.*).
// It owns the scheduler and hotkeys; it never draws anything.
type App struct {
	ctx          context.Context
	mu           sync.Mutex
	settings     model.Settings
	sched        *engine.Scheduler
	hk           *engine.Hotkeys
	logs         []LogLine
	file         *fileLog
	boundKey     string
	ov           *overlay.Overlay
	tr           *tray.Tray
	quitting     atomic.Bool
	updateMu     sync.Mutex
	updating     bool
	profile      *os.File
	emitCh       chan LogLine
	iconMu       sync.Mutex
	icons        map[string]string // exe path -> PNG data URL ("" = none)
	stream       *streamer
	botMu        sync.Mutex
	clickN       map[string]int
	clickAt      map[string]time.Time
	lastAct      map[string]string // what the bot did last, e.g. "คลิก", "กด e"
	lastClickLog time.Time
	botPos       map[string][2]int // job id -> last tap (virtual-screen pixels): the bot's own cursor
}

type LogLine struct {
	Time string `json:"time"`
	Msg  string `json:"msg"`
}

type WindowDTO struct {
	HWND      uint64 `json:"hwnd"`
	Title     string `json:"title"`
	Program   string `json:"program"`
	PID       uint32 `json:"pid"`
	Minimized bool   `json:"minimized"`
	Monitor   int    `json:"monitor"` // -1 when unknown (e.g. minimized)
	Icon      string `json:"icon"`    // PNG data URL of the program's icon, "" if none
}

type MonitorDTO struct {
	Index   int  `json:"index"`
	L       int  `json:"l"`
	T       int  `json:"t"`
	W       int  `json:"w"`
	H       int  `json:"h"`
	Primary bool `json:"primary"`
}

type JobStateDTO struct {
	ID         string  `json:"id"`
	State      string  `json:"state"`
	Rounds     int     `json:"rounds"`
	Clicks     int     `json:"clicks"`
	Skipped    int     `json:"skipped"`
	Late       int     `json:"late"`
	ActiveS    float64 `json:"activeS"`
	CPSRecent  float64 `json:"cpsRecent"`
	CPSAvg     float64 `json:"cpsAvg"`
	CPSTarget  float64 `json:"cpsTarget"`
	LastAction string  `json:"lastAction"`
	Error      string  `json:"error"`
	Window     string  `json:"window"`
	NextInMs   int64   `json:"nextInMs"`   // ms until the next round; -1 = not scheduled
	WaitReason string  `json:"waitReason"` // why the job is waiting, "" when it is not
}

type StateDTO struct {
	Running bool          `json:"running"`
	Jobs    []JobStateDTO `json:"jobs"`
}

// StreamDTO describes the live preview of a job's target: where to load the MJPEG stream from, and the geometry
// the page needs to turn a click on the picture into a window / screen coordinate.
type StreamDTO struct {
	URL    string `json:"url"`
	L      int    `json:"l"` // captured area in virtual-screen pixels (client area of the target window)
	T      int    `json:"t"`
	W      int    `json:"w"`
	H      int    `json:"h"`
	Title  string `json:"title"`
	Screen bool   `json:"screen"` // true = a whole monitor (unguarded job), false = the target window
	Error  string `json:"error"`
}

type DryRunDTO struct {
	Lines   []string `json:"lines"`
	Summary []string `json:"summary"`
	Error   string   `json:"error"`
}

// UpdateDTO is the in-app updater's state after checking GitHub Releases.
type UpdateDTO struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	Notes     string `json:"notes"`
	Size      int64  `json:"size"`
	Error     string `json:"error"`
}

func NewApp() *App {
	return &App{hk: engine.NewHotkeys(winapi.KeyDown, 15*time.Millisecond), icons: map[string]string{},
		emitCh: make(chan LogLine, 256)}
}

// iconFor returns the program's icon as a PNG data URL (cached; "" when it has none).
func (a *App) iconFor(path string) string {
	if path == "" {
		return ""
	}
	a.iconMu.Lock()
	defer a.iconMu.Unlock()
	if v, ok := a.icons[path]; ok {
		return v
	}
	url := ""
	if img, err := winapi.ExeIcon(path, 64); err == nil {
		var buf bytes.Buffer
		if png.Encode(&buf, img) == nil {
			url = "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
		}
	}
	a.icons[path] = url
	return url
}

// overlayData feeds the on-screen frame with the running jobs (nothing at all when the user turned the frame off).
func (a *App) overlayData() []overlay.JobView {
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	if !s.OverlayHUD {
		return nil
	}
	stats := a.sched.Snapshot()
	byID := map[string]engine.JobStat{}
	for _, st := range stats {
		byID[st.ID] = st
	}
	views := make([]overlay.JobView, 0, len(s.Jobs))
	for _, j := range s.Jobs {
		st := byID[j.ID]
		views = append(views, overlay.JobView{ID: j.ID, Name: j.Name, Color: j.Color, State: st.State, HWND: st.HWND, Clicks: st.Clicks, Reason: st.WaitReason, LastClick: a.lastClick(j.ID), LastAct: a.lastActOf(j.ID)})
	}
	return views
}

// onAction moves the bot's own cursor to where it just tapped / clicked (on screen and in the live preview).
func (a *App) onAction(act engine.Action) {
	if act.Kind == "drag" && act.HasPos { // progress of a drag: trail line + the bot's arrow follows
		if a.ov != nil {
			a.ov.SetDrag(act.JobID, act.X0, act.Y0, act.X, act.Y, act.Done)
			a.ov.SetBot(act.JobID, act.X, act.Y, false)
		}
		return
	}
	if act.Kind != "drag" && act.Text != "" { // any finished action: the badge says what was done and when
		a.botMu.Lock()
		if a.clickAt == nil {
			a.clickAt = map[string]time.Time{}
		}
		if a.lastAct == nil {
			a.lastAct = map[string]string{}
		}
		a.clickAt[act.JobID] = time.Now()
		a.lastAct[act.JobID] = actVerb(act)
		a.botMu.Unlock()
	}
	if !act.HasPos || act.Kind != "click" {
		return
	}
	a.botMu.Lock()
	if a.botPos == nil {
		a.botPos = map[string][2]int{}
	}
	if a.clickN == nil {
		a.clickN = map[string]int{}
	}
	a.botPos[act.JobID] = [2]int{act.X, act.Y}
	a.clickN[act.JobID]++
	n := a.clickN[act.JobID]
	logIt := time.Since(a.lastClickLog) >= 10*time.Second // proof of life without flooding the log at high click rates
	if logIt {
		a.lastClickLog = time.Now()
	}
	a.botMu.Unlock()
	if logIt {
		a.log(fmt.Sprintf("คลิกสำเร็จ รวม %d ครั้ง (ล่าสุดที่ %d,%d)", n, act.X, act.Y))
	}
	if a.ov != nil {
		if !act.Device { // an Android tap is in device pixels: nothing to draw on the PC screen
			a.ov.SetBot(act.JobID, act.X, act.Y, true)
		}
	}
}

func (a *App) lastActOf(jobID string) string {
	a.botMu.Lock()
	defer a.botMu.Unlock()
	return a.lastAct[jobID]
}

// actVerb names a finished action for the badge ("คลิก", "กด e", "ลาก", "เลื่อนล้อ", "กดค้าง e").
func actVerb(act engine.Action) string {
	switch act.Kind {
	case "click":
		if strings.HasPrefix(act.Text, "ลาก") {
			return "ลาก"
		}
		return "คลิก"
	case "scroll":
		return "เลื่อนล้อ"
	}
	return act.Text // key / hold already read "กด e" / "กดค้าง e"
}

func (a *App) lastClick(jobID string) time.Time {
	a.botMu.Lock()
	defer a.botMu.Unlock()
	return a.clickAt[jobID]
}

func (a *App) botCursor(jobID string) ([2]int, bool) {
	a.botMu.Lock()
	defer a.botMu.Unlock()
	p, ok := a.botPos[jobID]
	return p, ok
}

// ---------------------------------------------------------------- lifecycle

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	if p := os.Getenv("BFB_CPUPROFILE"); p != "" { // developer aid: write a Go CPU profile for the whole session
		if f, err := os.Create(p); err == nil {
			_ = pprof.StartCPUProfile(f)
			a.profile = f
		}
	}
	go func() {
		for line := range a.emitCh {
			wruntime.EventsEmit(ctx, "log", line)
		}
	}()
	a.file = newFileLog(config.Dir())
	s, notes := config.Load("")
	for i := range s.Jobs {
		if s.Jobs[i].Normalize() {
			notes = append(notes, s.Jobs[i].Name+": เปลี่ยนเป็นพิกัดอิงหน้าต่างแล้ว (ย้ายหน้าต่างได้ จุดยังตรง) — เช็คจุดคลิกในแท็บ “ท่าและจุดคลิก” อีกครั้ง เพราะจุดเดิมอิงตำแหน่งบนจอ")
		}
	}
	a.settings = s
	a.sched = engine.New(engine.Options{
		Log:      a.log,
		OnAction: a.onAction,
		ADB:      adbProxy{a},
		Setup:    func() func() { return winapi.HighResTimer(1) },
		OnStopTimeout: func() { // a hang: keep evidence for the developer
			if f, err := os.Create(filepath.Join(config.Dir(), "logs", "hang-stacks.txt")); err == nil {
				_ = pprof.Lookup("goroutine").WriteTo(f, 2)
				f.Close()
			}
		},
	})
	a.sched.SetJobs(s.Jobs)
	a.ov = overlay.New(a.overlayData)
	a.ov.Start()
	a.startStream()
	a.tr = tray.Start(tray.Actions{Show: a.showFromTray, StopAll: a.Stop, Quit: a.Quit})
	for _, n := range notes {
		a.log(n)
	}
	a.bindHotkeys()
	a.hk.Start()
	a.log("เริ่มโปรแกรม")
}

func (a *App) shutdown(ctx context.Context) {
	if a.tr != nil {
		a.tr.Stop()
	}
	a.hk.Stop()
	a.sched.Stop()
	a.ov.Stop()
	if a.stream != nil {
		a.stream.close()
	}
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	_ = config.Save(s, "")
	a.log("ปิดโปรแกรม")
	a.file.close()
	if a.profile != nil {
		pprof.StopCPUProfile()
		a.profile.Close()
	}
}

// beforeClose turns the window's X button into "hide to tray": the bot keeps working in the background.
// Only a real quit (F9, the tray menu, App.Quit) lets the window close.
func (a *App) beforeClose(ctx context.Context) bool {
	if a.quitting.Load() {
		return false
	}
	wruntime.WindowHide(a.ctx)
	a.log("ซ่อนลงถาด — ทำงานต่อเบื้องหลัง")
	return true
}

func (a *App) showFromTray() {
	wruntime.WindowShow(a.ctx)
	wruntime.WindowUnminimise(a.ctx)
	a.log("เปิดหน้าต่างจากถาด")
}

func (a *App) log(msg string) {
	line := LogLine{Time: time.Now().Format("15:04:05"), Msg: msg}
	a.mu.Lock()
	a.logs = append(a.logs, line)
	if len(a.logs) > 300 {
		a.logs = a.logs[len(a.logs)-300:]
	}
	a.mu.Unlock()
	if a.file != nil {
		a.file.write(line.Time + " " + msg)
	}
	select { // never block the caller (often the scheduler thread) on the UI: a worker emits to the page
	case a.emitCh <- line:
	default:
	}
}

func (a *App) bindHotkeys() {
	a.mu.Lock()
	s := a.settings
	fp := s.HotkeyToggle + "|" + s.HotkeyExit + "|" + s.HotkeyPick
	for _, j := range s.Jobs {
		fp += "|" + j.ID + ":" + j.Hotkey + ":" + j.Trigger
	}
	if fp == a.boundKey {
		a.mu.Unlock()
		return
	}
	a.boundKey = fp
	a.mu.Unlock()
	a.hk.Clear()
	bind := func(name string, cb func()) {
		c, ok := model.ParseHotkey(name)
		if !ok {
			a.log("ปุ่มลัด " + name + " ไม่ถูกต้อง — ข้าม")
			return
		}
		a.hk.BindCombo(c, cb)
	}
	bind(s.HotkeyToggle, a.hotkeyToggle)
	bind(s.HotkeyExit, a.hotkeyExit)
	bind(s.HotkeyPick, a.hotkeyPick)
	for _, j := range s.Jobs {
		if j.Hotkey == "" {
			continue
		}
		id := j.ID
		bind(j.Hotkey, func() { a.hotkeyJob(id) })
	}
}

// hotkeyJob runs one job's own hotkey against the current settings: once = press (one burst), hotkey = toggle on/off.
func (a *App) hotkeyJob(id string) {
	a.mu.Lock()
	var job model.Job
	found := false
	for _, j := range a.settings.Jobs {
		if j.ID == id {
			job, found = j, true
			break
		}
	}
	a.mu.Unlock()
	if !found {
		return
	}
	if !job.Enabled {
		a.log("ข้าม: " + job.Name + " ปิดใช้งานอยู่")
		return
	}
	switch job.TriggerValue() {
	case model.TriggerOnce:
		started, err := a.sched.PressJob(id)
		if err != nil {
			a.log(job.Name + ": " + err.Error())
			return
		}
		if started {
			a.log(fmt.Sprintf("%s: เริ่มชุดด้วยปุ่มลัด (%d รอบ)", job.Name, max(1, job.Plan.BurstCount)))
		}
	case model.TriggerHotkey:
		on, err := a.sched.ToggleJob(id)
		if err != nil {
			a.log(job.Name + ": " + err.Error())
			return
		}
		if on {
			a.log(job.Name + ": เปิดด้วยปุ่มลัด")
		} else {
			a.log(job.Name + ": หยุดด้วยปุ่มลัด")
		}
	}
}

func (a *App) hotkeyToggle() {
	if a.sched.Running() {
		go a.sched.Stop()
		a.log("หยุดทำงาน (ปุ่มลัด)")
		return
	}
	if msg := a.Start(); msg != "" {
		a.log("เริ่มไม่ได้: " + msg)
	}
}

func (a *App) hotkeyExit() {
	go func() {
		a.sched.Stop()
		a.quitting.Store(true)
		wruntime.Quit(a.ctx)
	}()
}

func (a *App) hotkeyPick() {
	x, y := winapi.CursorPos()
	fg := winapi.Foreground()
	ev := map[string]any{"x": x, "y": y, "title": fg.Title, "program": fg.Program, "own": fg.PID == winapi.OwnPID()}
	if cr, ok := winapi.ClientRect(fg.HWND); ok {
		ev["clientL"], ev["clientT"], ev["clientW"], ev["clientH"] = cr.L, cr.T, cr.W(), cr.H()
	}
	wruntime.EventsEmit(a.ctx, "pick", ev)
}

// ---------------------------------------------------------------- settings

func (a *App) GetSettings() model.Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.settings
}

// SaveSettings applies and persists the settings, and returns the (Thai) problems found. Problems do not
// block saving — half-finished work is kept — but Start refuses until they are fixed.
func (a *App) SaveSettings(s model.Settings) []string {
	for i := range s.Jobs {
		s.Jobs[i].Normalize()
	}
	errs := s.Validate()
	a.mu.Lock()
	a.settings = s
	a.mu.Unlock()
	a.sched.SetJobs(s.Jobs)
	a.bindHotkeys()
	if err := config.Save(s, ""); err != nil {
		errs = append(errs, "บันทึกไม่ได้: "+err.Error())
	}
	return errs
}

// NewJob returns a fresh job with an unused id, name and colour (the UI adds it to the list).
func (a *App) NewJob() model.Job {
	a.mu.Lock()
	defer a.mu.Unlock()
	used := map[string]bool{}
	colors := map[string]bool{}
	for _, j := range a.settings.Jobs {
		used[j.ID] = true
		colors[j.Color] = true
	}
	n := 1
	for used[fmt.Sprintf("job%d", n)] {
		n++
	}
	color := model.JobColors[len(model.JobColors)-1]
	for _, c := range model.JobColors {
		if !colors[c] {
			color = c
			break
		}
	}
	return model.DefaultJob(fmt.Sprintf("job%d", n), fmt.Sprintf("งานที่ %d", n), color)
}

// ---------------------------------------------------------------- run control

// Start returns "" on success, otherwise the reason it could not start.
func (a *App) Start() string {
	if err := a.sched.Start(); err != nil {
		return err.Error()
	}
	a.log("เริ่มทำงาน")
	return ""
}

func (a *App) Stop() {
	if a.sched.Running() {
		a.sched.Stop()
		a.log("หยุดทำงาน")
	}
}

func (a *App) State() StateDTO {
	st := a.sched.Snapshot()
	out := StateDTO{Running: a.sched.Running(), Jobs: make([]JobStateDTO, 0, len(st))}
	for _, s := range st {
		out.Jobs = append(out.Jobs, JobStateDTO{ID: s.ID, State: s.State, Rounds: s.Rounds, Clicks: s.Clicks,
			Skipped: s.Skipped, Late: s.Late, ActiveS: s.ActiveS, CPSRecent: s.CPSRecent, CPSAvg: s.CPSAvg,
			CPSTarget: s.CPSTarget, LastAction: s.LastAction, Error: s.Error, Window: s.Window,
			NextInMs: s.NextInMs, WaitReason: s.WaitReason})
	}
	return out
}

func (a *App) Logs() []LogLine {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]LogLine(nil), a.logs...)
}

func (a *App) Quit() {
	a.quitting.Store(true)
	wruntime.Quit(a.ctx)
}

// ---------------------------------------------------------------- in-app update (GitHub Releases)

// AppVersion returns the running build's version.
func (a *App) AppVersion() string { return appVersion }

// CheckUpdate asks GitHub for the newest public release and compares it with AppVersion.
func (a *App) CheckUpdate() UpdateDTO {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r := (&update.Client{}).Check(ctx, appVersion)
	return UpdateDTO{Current: r.Current, Latest: r.Latest, Available: r.Available, Notes: r.Notes, Size: r.Size, Error: r.Error}
}

// InstallUpdate downloads the newest release, verifies its sha256, hands over to the --apply-update helper and quits
// so the helper can swap the executable and start the new build. Returns "" when that is under way, else the reason.
func (a *App) InstallUpdate() string {
	a.updateMu.Lock()
	if a.updating {
		a.updateMu.Unlock()
		return "กำลังอัปเดตอยู่แล้ว"
	}
	a.updating = true
	a.updateMu.Unlock()
	fail := func(msg string) string {
		a.updateMu.Lock()
		a.updating = false
		a.updateMu.Unlock()
		a.log(msg)
		return msg
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	dl, err := (&update.Client{}).Prepare(ctx, appVersion, update.Dir(config.Dir()))
	cancel()
	if err != nil {
		if errors.Is(err, update.ErrUpToDate) {
			return fail("เป็นเวอร์ชันล่าสุดแล้ว (v" + appVersion + ")")
		}
		return fail(err.Error())
	}
	exe, err := os.Executable()
	if err != nil {
		return fail("หา path ของโปรแกรมไม่พบ: " + err.Error())
	}
	if err := update.LaunchHelper(exe, dl.Path, os.Getpid()); err != nil {
		return fail("เริ่มตัวช่วยอัปเดตไม่ได้: " + err.Error())
	}
	a.log("กำลังอัปเดตเป็น v" + dl.Version + " — จะปิดแล้วเปิดโปรแกรมใหม่")
	go func() {
		time.Sleep(250 * time.Millisecond) // let the call return so the page can show "กำลังรีสตาร์ต"
		a.sched.Stop()
		a.quitting.Store(true)
		wruntime.Quit(a.ctx)
	}()
	return ""
}

// ---------------------------------------------------------------- screen / windows

func (a *App) Monitors() []MonitorDTO {
	var out []MonitorDTO
	for _, m := range winapi.Monitors() {
		out = append(out, MonitorDTO{m.Index, m.Rect.L, m.Rect.T, m.Rect.W(), m.Rect.H(), m.Primary})
	}
	return out
}

func toDTO(w winapi.Window, mons []winapi.Monitor) WindowDTO {
	mon := -1
	if !w.Minimized {
		mon = engine.MonitorOf(mons, w.Rect)
	}
	return WindowDTO{HWND: uint64(w.HWND), Title: w.Title, Program: w.Program, PID: w.PID, Minimized: w.Minimized, Monitor: mon}
}

func (a *App) windowDTO(w winapi.Window, mons []winapi.Monitor) WindowDTO {
	d := toDTO(w, mons)
	d.Icon = a.iconFor(w.Path)
	return d
}

// ListWindows lists the other programs' windows the user can choose as a target (never our own).
func (a *App) ListWindows() []WindowDTO {
	mons, own := winapi.Monitors(), winapi.OwnPID()
	out := []WindowDTO{}
	for _, w := range winapi.Windows() {
		if w.PID != own && w.Program != "" {
			out = append(out, a.windowDTO(w, mons))
		}
	}
	return out
}

// WaitForWindow waits for the user to bring another program to the front ("click the window you want")
// and returns it. Empty result (hwnd 0) on timeout.
func (a *App) WaitForWindow(timeoutMs int) WindowDTO {
	own, mons := winapi.OwnPID(), winapi.Monitors()
	deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)
	var last uintptr
	var since time.Time
	for time.Now().Before(deadline) {
		fg := winapi.Foreground()
		if fg.HWND != 0 && fg.PID != own && fg.Title != "" && fg.Program != "" {
			if fg.HWND != last {
				last, since = fg.HWND, time.Now()
			} else if time.Since(since) > 400*time.Millisecond { // settled, not just passing through
				return a.windowDTO(fg, mons)
			}
		} else {
			last = 0
		}
		time.Sleep(60 * time.Millisecond)
	}
	return WindowDTO{}
}

// StreamInfo returns the live-preview URL for a job plus the current geometry of what it shows. The page calls it
// when the preview opens and every few seconds afterwards (a resized window changes the click mapping).
func (a *App) StreamInfo(jobID string, width int) StreamDTO {
	if a.stream == nil {
		return StreamDTO{Error: "สตรีมภาพไม่พร้อม"}
	}
	t := a.previewTarget(jobID)
	if t.err != "" {
		return StreamDTO{Error: t.err, Title: t.title}
	}
	width = min(max(width, 320), streamMaxWidth)
	return StreamDTO{URL: a.stream.url(jobID, width), L: t.client.L, T: t.client.T, W: t.client.W(), H: t.client.H(),
		Title: t.title, Screen: t.isScr}
}

// DryRun simulates the enabled jobs for `seconds` on a virtual clock. Nothing real is sent.
func (a *App) DryRun(seconds int) DryRunDTO {
	a.mu.Lock()
	var jobs []model.Job
	for _, j := range a.settings.EnabledJobs() {
		if j.TriggerValue() == model.TriggerGlobal {
			jobs = append(jobs, j)
		}
	}
	a.mu.Unlock()
	if len(jobs) == 0 {
		return DryRunDTO{Error: "ไม่มีงานโหมดเริ่มพร้อมกันที่เปิดใช้งาน"}
	}
	if errs := model.ValidateJobs(jobs); len(errs) > 0 {
		return DryRunDTO{Error: errs[0]}
	}
	seconds = min(max(seconds, 1), 120)
	ev, stats, err := engine.DryRunFull(jobs, time.Duration(seconds)*time.Second, time.Now().UnixNano())
	if err != nil {
		return DryRunDTO{Error: err.Error()}
	}
	out := DryRunDTO{}
	for i, st := range stats {
		out.Summary = append(out.Summary, fmt.Sprintf("%s: %d คลิก (≈%.1f/วิ เป้า %.1f) · รอบช้า %d", jobs[i].Name,
			st.Clicks, float64(st.Clicks)/float64(seconds), st.CPSTarget, st.Late))
	}
	for i, e := range ev {
		if i >= 400 {
			out.Lines = append(out.Lines, fmt.Sprintf("… และอีก %d รายการ", len(ev)-400))
			break
		}
		out.Lines = append(out.Lines, e.String())
	}
	return out
}

// ---------------------------------------------------------------- Android emulator (adb)

func (a *App) adbClient() adb.Client {
	a.mu.Lock()
	defer a.mu.Unlock()
	return adb.Client{Path: a.settings.AdbPath}
}

// adbProxy lets the scheduler use whatever adb path the settings hold right now.
type adbProxy struct{ a *App }

func (p adbProxy) Size(serial string) (int, int, error) { return p.a.adbClient().Size(serial) }
func (p adbProxy) Tap(serial string, x, y int) error    { return p.a.adbClient().Tap(serial, x, y) }
func (p adbProxy) Swipe(serial string, x1, y1, x2, y2, ms int) error {
	return p.a.adbClient().Swipe(serial, x1, y1, x2, y2, ms)
}
func (p adbProxy) Key(serial string, code int) error { return p.a.adbClient().Key(serial, code) }

type AdbDTO struct {
	Devices []adb.Device `json:"devices"`
	Error   string       `json:"error"`
	Path    string       `json:"path"`
}

// emulatorPorts are the network addresses the popular emulators listen on for adb.
var emulatorPorts = []string{"127.0.0.1:5555", "127.0.0.1:5565", "127.0.0.1:16384", "127.0.0.1:21503", "127.0.0.1:62001"}

// ListAdbDevices lists connected emulators / devices (trying the usual emulator ports first when none is connected).
func (a *App) ListAdbDevices() AdbDTO {
	c := a.adbClient()
	path, err := c.Find()
	if err != nil {
		return AdbDTO{Error: err.Error()}
	}
	list, err := c.Devices()
	if err == nil && len(list) == 0 {
		for _, addr := range emulatorPorts {
			_ = c.Connect(addr)
		}
		list, err = c.Devices()
	}
	if err != nil {
		return AdbDTO{Path: path, Error: err.Error()}
	}
	out := AdbDTO{Path: path, Devices: list}
	if len(list) == 0 {
		out.Error = "ยังไม่พบอุปกรณ์ — เปิดโปรแกรมจำลองและเปิด “ADB debugging” ในการตั้งค่าของมัน"
	}
	return out
}

// SetAdbPath saves the adb.exe to use ("" = find automatically). Returns "" or the problem.
func (a *App) SetAdbPath(path string) string {
	path = strings.TrimSpace(path)
	if path != "" {
		if _, err := (adb.Client{Path: path}).Find(); err != nil {
			return err.Error()
		}
	}
	a.mu.Lock()
	a.settings.AdbPath = path
	s := a.settings
	a.mu.Unlock()
	if err := config.Save(s, ""); err != nil {
		return "บันทึกไม่ได้: " + err.Error()
	}
	return ""
}
