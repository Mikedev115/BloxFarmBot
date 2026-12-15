package engine

import (
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bloxfarmbot/internal/human"
	"bloxfarmbot/internal/model"
	"bloxfarmbot/internal/winapi"
)

const (
	StateStopped = "stopped"
	StateRunning = "running"
	StateWaiting = "waiting_window"

	resolveEvery = 2 * time.Second       // re-find the target window (it may have moved / been recreated)
	focusGrace   = 3 * time.Second       // after Start we may pull focus once from our own window
	settle       = 30 * time.Millisecond // let a freshly focused window start accepting input
	lateAfter    = 50 * time.Millisecond
)

var errAbort = errors.New("round aborted") // focus lost mid-round: not a failure, just stop sending

// Action is reported to the UI/overlay for every click/key/scroll.
type Action struct {
	JobID  string
	Kind   string // click | key | hold | scroll
	X, Y   int
	HasPos bool
	Text   string
	Button string
	// drag progress (Kind == "drag"): X,Y is where the pointer is now, X0,Y0 where the drag started, Done on the last one.
	X0, Y0 int
	Done   bool
	Device bool // X,Y are Android device pixels, not PC screen pixels
}

type JobStat struct {
	ID         string
	State      string
	Rounds     int
	Clicks     int
	Skipped    int
	Late       int // rounds that started >50 ms after they were due (input device is shared)
	ActiveS    float64
	CPSRecent  float64
	CPSAvg     float64
	CPSTarget  float64
	LastAction string
	Error      string
	Window     string // title of the resolved target window
	HWND       uintptr
	// NextInMs is how long until this job's next round is due; -1 when the job is not scheduled
	// (stopped / disabled). While waiting for a window it is the short retry delay, so the UI
	// should only show it as a countdown when State == StateRunning.
	NextInMs int64
	// WaitReason says why a waiting job waits ("" unless State == StateWaiting), e.g. who is in front of the target.
	WaitReason string
}

type Options struct {
	OS       OS
	Clock    Clock
	Seed     int64
	Log      func(string)
	OnAction func(Action)
	ADB      ADB                     // Android emulator driver (nil = adb jobs wait with an error)
	Setup    func() (cleanup func()) // e.g. raise timer resolution while running
	// OnStopTimeout runs when Stop could not finish in 3 s (a hang): the app uses it to dump goroutine stacks.
	OnStopTimeout func()
}

// ADB is what an Android-emulator job needs: touches injected inside the emulator, so the PC's mouse and focus are
// never involved.
type ADB interface {
	Size(serial string) (int, int, error)
	Tap(serial string, x, y int) error
	Swipe(serial string, x1, y1, x2, y2, ms int) error
	Key(serial string, code int) error
}

type jobState struct {
	job   model.Job
	plan  atomic.Pointer[model.Plan]
	style human.Style
	rng   *rand.Rand
	pacer *Pacer

	hwnd       uintptr
	title      string
	resolvedAt time.Time

	dueAt, nextDue, lastRun time.Time
	state                   string
	segStart                time.Time
	active                  time.Duration

	rounds, clicks, skipped, late int
	clickTimes                    []time.Time
	lastAction, lastErr           string
	waitWhy                       string
	adbW, adbH                    int
	adbAt                         time.Time
	blocked                       string // touch job: what covers the tap point right now ("" = nothing)
	warnedCursor                  bool
}

type Scheduler struct {
	opt   Options
	os    OS
	adb   ADB
	clock Clock
	seed  int64

	mu         sync.Mutex
	jobs       map[string]*jobState
	order      []string
	active     map[string]bool // job wants to run
	pending    map[string]int  // remaining rounds of a once job
	globalOn   bool            // the global Start session is on
	running    bool
	stopCh     chan struct{}
	stopClosed bool
	done       chan struct{}
	grace      time.Time
	kick       chan struct{}

	heldKeys    map[int]bool
	heldButtons map[string]bool
	heldTouch   *[2]int // where our synthetic finger is currently down (nil = up)
}

func New(o Options) *Scheduler {
	if o.OS == nil {
		o.OS = WinOS{}
	}
	if o.Clock == nil {
		o.Clock = RealClock{}
	}
	if o.Seed == 0 {
		o.Seed = time.Now().UnixNano()
	}
	return &Scheduler{opt: o, os: o.OS, adb: o.ADB, clock: o.Clock, seed: o.Seed, jobs: map[string]*jobState{},
		active: map[string]bool{}, pending: map[string]int{},
		kick: make(chan struct{}, 1), heldKeys: map[int]bool{}, heldButtons: map[string]bool{}}
}

func (s *Scheduler) logf(format string, a ...any) {
	if s.opt.Log != nil {
		s.opt.Log(fmt.Sprintf(format, a...))
	}
}

func (s *Scheduler) wake() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func hashID(id string) int64 {
	h := fnv.New64a()
	h.Write([]byte(id))
	return int64(h.Sum64() >> 1)
}

func sameTarget(a, b model.Target) bool {
	if a.Program != b.Program || a.Title != b.Title {
		return false
	}
	if (a.Monitor == nil) != (b.Monitor == nil) {
		return false
	}
	return a.Monitor == nil || *a.Monitor == *b.Monitor
}

// ---------------------------------------------------------------- configuration

// SetJobs replaces the job list. Existing jobs keep their counters and pacing; edits apply from the next round.
func (s *Scheduler) SetJobs(jobs []model.Job) {
	s.mu.Lock()
	now := s.clock.Now()
	keep := map[string]bool{}
	order := make([]string, 0, len(jobs))
	for _, jb := range jobs {
		jb.Normalize() // targeted jobs are always window-relative
		keep[jb.ID] = true
		order = append(order, jb.ID)
		plan := jb.Plan
		j := s.jobs[jb.ID]
		isNew := j == nil
		if isNew {
			j = &jobState{state: StateStopped, nextDue: now, dueAt: now}
			j.rng = rand.New(rand.NewSource(s.seed + hashID(jb.ID)))
			j.plan.Store(&plan)
			j.style = human.For(jb.Humanness, jb.Speed, j.rng)
			j.pacer = NewPacer(func() model.Plan { return *j.plan.Load() }, j.rng)
			s.jobs[jb.ID] = j
		} else {
			if j.job.Humanness != jb.Humanness || j.job.Speed != jb.Speed {
				j.style = human.For(jb.Humanness, jb.Speed, j.rng)
			}
			if !sameTarget(j.job.Target, jb.Target) {
				j.hwnd = 0
			}
			j.plan.Store(&plan)
		}
		wasEnabled := !isNew && j.job.Enabled
		wasTrigger := ""
		if !isNew {
			wasTrigger = j.job.TriggerValue()
		}
		wasActive := !isNew && s.active[jb.ID]
		j.job = jb
		if !isNew && wasActive && (!jb.Enabled || wasTrigger != jb.TriggerValue()) {
			delete(s.active, jb.ID)
			delete(s.pending, jb.ID)
			s.setStateLocked(j, StateStopped, now)
		} else if !isNew && !jb.Enabled && wasEnabled {
			s.setStateLocked(j, StateStopped, now)
		}
		if s.globalOn && jb.Enabled && !wasEnabled && jb.TriggerValue() == model.TriggerGlobal {
			j.nextDue, j.dueAt, j.lastRun = now, now, time.Time{}
			s.active[jb.ID] = true
			s.setStateLocked(j, StateRunning, now)
		}
	}
	for id, j := range s.jobs {
		if !keep[id] {
			delete(s.active, id)
			delete(s.pending, id)
			s.setStateLocked(j, StateStopped, now)
			delete(s.jobs, id)
		}
	}
	s.order = order
	if len(s.active) > 0 && !s.running {
		s.startLoopLocked(now)
	}
	s.mu.Unlock()
	s.wake()
}

func (s *Scheduler) setStateLocked(j *jobState, st string, now time.Time) {
	if j.state == st {
		return
	}
	if j.state == StateRunning && !j.segStart.IsZero() {
		j.active += now.Sub(j.segStart)
		j.segStart = time.Time{}
	}
	if st == StateRunning {
		j.segStart = now
	}
	j.state = st
}

func (s *Scheduler) setState(j *jobState, st string) {
	s.mu.Lock()
	s.setStateLocked(j, st, s.clock.Now())
	s.mu.Unlock()
}

// ---------------------------------------------------------------- control

func (s *Scheduler) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// resetJobLocked clears a job's counters and timing so it can start a fresh run (s.mu held).
func (s *Scheduler) resetJobLocked(j *jobState, now time.Time) {
	j.rounds, j.clicks, j.skipped, j.late = 0, 0, 0, 0
	j.clickTimes, j.lastErr, j.lastAction, j.warnedCursor, j.blocked = nil, "", "", false, ""
	j.active, j.segStart = 0, time.Time{}
	j.hwnd, j.resolvedAt, j.title = 0, time.Time{}, ""
	j.nextDue, j.dueAt, j.lastRun = now, now, time.Time{}
	j.state = StateStopped
}

// startJobsLocked validates and activates every enabled global-trigger job (s.mu held).
func (s *Scheduler) startJobsLocked(now time.Time) error {
	var enabled []model.Job
	for _, id := range s.order {
		j := s.jobs[id]
		if j.job.Enabled && j.job.TriggerValue() == model.TriggerGlobal {
			enabled = append(enabled, j.job)
		}
	}
	if len(enabled) == 0 {
		return errors.New("ไม่มีงานโหมดเริ่มพร้อมกันที่เปิดใช้งาน")
	}
	if errs := model.ValidateJobs(enabled); len(errs) > 0 {
		return errors.New(errs[0])
	}
	for _, id := range s.order {
		j := s.jobs[id]
		if j.job.Enabled && j.job.TriggerValue() == model.TriggerGlobal {
			s.resetJobLocked(j, now)
			s.setStateLocked(j, StateRunning, now)
			s.active[id] = true
		}
	}
	s.globalOn = true
	return nil
}

// setupLoopLocked allocates the channels for one worker run (s.mu held).
func (s *Scheduler) setupLoopLocked(now time.Time) (stop chan struct{}, done chan struct{}) {
	s.stopCh, s.stopClosed = make(chan struct{}), false
	s.done = make(chan struct{})
	s.grace = now.Add(focusGrace)
	s.running = true
	return s.stopCh, s.done
}

// startLoopLocked launches the worker goroutine unless one is already alive (s.mu held).
func (s *Scheduler) startLoopLocked(now time.Time) {
	if s.running {
		return
	}
	stop, done := s.setupLoopLocked(now)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if s.opt.Setup != nil {
			defer s.opt.Setup()()
		}
		s.loop(stop, time.Time{})
		s.finish(done)
	}()
}

// Start launches the scheduler goroutine for the enabled global-trigger jobs. It returns the first validation problem, if any.
func (s *Scheduler) Start() error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	now := s.clock.Now()
	if err := s.startJobsLocked(now); err != nil {
		s.mu.Unlock()
		return err
	}
	s.startLoopLocked(now)
	s.mu.Unlock()
	return nil
}

// RunVirtual runs synchronously for d of (virtual) time — used by dry-run and tests with a VirtualClock.
func (s *Scheduler) RunVirtual(d time.Duration) error {
	s.mu.Lock()
	now := s.clock.Now()
	if err := s.startJobsLocked(now); err != nil {
		s.mu.Unlock()
		return err
	}
	stop, done := s.setupLoopLocked(now)
	until := now.Add(d)
	s.mu.Unlock()
	s.loop(stop, until)
	s.mu.Lock()
	s.stopClosed = true // the virtual run ends at its deadline: finalize explicitly and never restart the loop
	s.mu.Unlock()
	s.finish(done)
	return nil
}

// ToggleJob switches one hotkey-triggered job on or off.
func (s *Scheduler) ToggleJob(id string) (nowActive bool, err error) {
	s.mu.Lock()
	j, ok := s.jobs[id]
	if !ok {
		s.mu.Unlock()
		return false, errors.New("ไม่พบงานนี้")
	}
	if !j.job.Enabled {
		s.mu.Unlock()
		return false, errors.New("งานนี้ปิดใช้งานอยู่")
	}
	if j.job.TriggerValue() != model.TriggerHotkey {
		s.mu.Unlock()
		return false, errors.New("งานนี้ไม่ได้ตั้งโหมดกดปุ่มลัด (hotkey)")
	}
	now := s.clock.Now()
	if s.active[id] {
		delete(s.active, id)
		delete(s.pending, id)
		s.setStateLocked(j, StateStopped, now)
		s.mu.Unlock()
		s.wake()
		return false, nil
	}
	if errs := j.job.Validate(); len(errs) > 0 {
		s.mu.Unlock()
		return false, errors.New(errs[0])
	}
	s.resetJobLocked(j, now)
	s.setStateLocked(j, StateRunning, now)
	s.active[id] = true
	s.startLoopLocked(now)
	s.mu.Unlock()
	s.wake()
	return true, nil
}

// PressJob starts one burst of a once-triggered job; a repeated press while it runs is ignored.
func (s *Scheduler) PressJob(id string) (started bool, err error) {
	s.mu.Lock()
	j, ok := s.jobs[id]
	if !ok {
		s.mu.Unlock()
		return false, errors.New("ไม่พบงานนี้")
	}
	if !j.job.Enabled {
		s.mu.Unlock()
		return false, errors.New("งานนี้ปิดใช้งานอยู่")
	}
	if j.job.TriggerValue() != model.TriggerOnce {
		s.mu.Unlock()
		return false, errors.New("งานนี้ไม่ได้ตั้งโหมดกดครั้งเดียว (once)")
	}
	if s.active[id] {
		s.mu.Unlock()
		return false, nil
	}
	if errs := j.job.Validate(); len(errs) > 0 {
		s.mu.Unlock()
		return false, errors.New(errs[0])
	}
	now := s.clock.Now()
	s.resetJobLocked(j, now)
	s.pending[id] = max(1, j.job.Plan.BurstCount)
	s.setStateLocked(j, StateRunning, now)
	s.active[id] = true
	s.startLoopLocked(now)
	s.mu.Unlock()
	s.wake()
	return true, nil
}

func (s *Scheduler) requestStop() {
	s.mu.Lock()
	if s.running && !s.stopClosed {
		close(s.stopCh)
		s.stopClosed = true
	}
	s.mu.Unlock()
	s.wake()
}

// Stop halts all jobs, releases held keys/buttons, and waits (briefly) for the worker to exit.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	s.globalOn = false
	s.active = map[string]bool{}
	s.pending = map[string]int{}
	done, wasRunning := s.done, s.running
	if wasRunning && !s.stopClosed {
		close(s.stopCh)
		s.stopClosed = true
	}
	s.mu.Unlock()
	s.wake()
	if !wasRunning {
		s.mu.Lock()
		now := s.clock.Now()
		for _, j := range s.jobs {
			s.setStateLocked(j, StateStopped, now)
		}
		s.mu.Unlock()
		return
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		s.logf("หยุดไม่ทัน 3 วิ — ปล่อยปุ่มที่ค้างเอง")
		if s.opt.OnStopTimeout != nil {
			s.opt.OnStopTimeout()
		}
		s.releaseHeld()
	}
}

func (s *Scheduler) finish(done chan struct{}) {
	s.releaseHeld()
	s.mu.Lock()
	now := s.clock.Now()
	explicit := s.stopClosed
	if explicit {
		s.active = map[string]bool{}
		s.pending = map[string]int{}
		s.globalOn = false
	}
	for id, j := range s.jobs {
		if !s.active[id] {
			s.setStateLocked(j, StateStopped, now)
		}
	}
	s.running = false
	close(done)
	if len(s.active) > 0 && !s.stopClosed {
		s.startLoopLocked(now)
	}
	s.mu.Unlock()
}

func (s *Scheduler) releaseHeld() {
	s.mu.Lock()
	keys, btns, touch := s.heldKeys, s.heldButtons, s.heldTouch
	s.heldKeys, s.heldButtons, s.heldTouch = map[int]bool{}, map[string]bool{}, nil
	s.mu.Unlock()
	if touch != nil {
		if err := s.os.TouchUp(touch[0], touch[1]); err != nil {
			s.logf("release touch failed: %v", err)
		}
	}
	for vk := range keys {
		if err := s.os.Key(vk, false); err != nil {
			s.logf("release key failed: %v", err)
		}
	}
	for b := range btns {
		if err := s.os.MouseButton(b, false); err != nil {
			s.logf("release button failed: %v", err)
		}
	}
}

func (s *Scheduler) fail(j *jobState, err error) {
	s.mu.Lock()
	j.lastErr = err.Error()
	s.mu.Unlock()
	s.logf("engine error (%s): %v", j.job.Name, err)
	s.requestStop()
}

// ---------------------------------------------------------------- snapshot

func (s *Scheduler) Snapshot() []JobStat {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	out := make([]JobStat, 0, len(s.order))
	for _, id := range s.order {
		j := s.jobs[id]
		active := j.active
		if !j.segStart.IsZero() {
			active += now.Sub(j.segStart)
		}
		recent := 0.0
		var window []time.Time
		for _, t := range j.clickTimes {
			if now.Sub(t) <= 2*time.Second {
				window = append(window, t)
			}
		}
		if len(window) >= 2 && window[len(window)-1].After(window[0]) {
			recent = float64(len(window)-1) / window[len(window)-1].Sub(window[0]).Seconds()
		}
		avg := 0.0
		if active > 0 {
			avg = float64(j.clicks) / active.Seconds()
		}
		nextIn := int64(-1)
		if j.job.Enabled && j.state != StateStopped && s.active[id] && !j.nextDue.IsZero() {
			nextIn = max(0, j.nextDue.Sub(now).Milliseconds())
		}
		out = append(out, JobStat{ID: id, State: j.state, Rounds: j.rounds, Clicks: j.clicks, Skipped: j.skipped,
			Late: j.late, ActiveS: active.Seconds(), CPSRecent: recent, CPSAvg: avg,
			CPSTarget: j.job.Plan.TargetRate(), LastAction: j.lastAction, Error: j.lastErr, Window: j.title, HWND: j.hwnd,
			NextInMs: nextIn, WaitReason: map[bool]string{true: j.waitWhy}[j.state == StateWaiting]})
		if j.state == StateRunning && j.blocked != "" { // a touch job whose taps are being covered is not really working
			out[len(out)-1].State, out[len(out)-1].WaitReason = StateWaiting, j.blocked
		}
	}
	return out
}

// ---------------------------------------------------------------- main loop

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (s *Scheduler) pickNext() *jobState {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *jobState
	for _, id := range s.order {
		j := s.jobs[id]
		if !j.job.Enabled || !s.active[id] {
			continue
		}
		if best == nil || j.nextDue.Before(best.nextDue) ||
			(j.nextDue.Equal(best.nextDue) && j.lastRun.Before(best.lastRun)) {
			best = j
		}
	}
	return best
}

func (s *Scheduler) loop(stop <-chan struct{}, until time.Time) {
	for !closed(stop) {
		if !until.IsZero() && !s.clock.Now().Before(until) {
			return
		}
		j := s.pickNext()
		if j == nil {
			return // nothing active to run: finish() ends the session
		}
		s.mu.Lock()
		id := j.job.ID
		due := j.nextDue
		s.mu.Unlock()
		if wait := due.Sub(s.clock.Now()); wait > 0 {
			if !s.clock.Sleep(wait, s.kick) {
				continue // woken (config change / stop): pick again
			}
		}
		if closed(stop) {
			return
		}
		if !until.IsZero() && !s.clock.Now().Before(until) {
			return
		}
		// A job may have been switched off while we slept (VirtualClock does not interrupt on s.kick).
		s.mu.Lock()
		live := s.active[id] && j.job.Enabled
		s.mu.Unlock()
		if !live {
			continue
		}
		s.service(j, stop)
	}
}

func (s *Scheduler) retryIn(j *jobState, d time.Duration) {
	s.mu.Lock()
	j.nextDue = s.clock.Now().Add(d)
	s.mu.Unlock()
}

// waiting parks j for `retry` and says why (once per transition, so the log stays readable).
func (s *Scheduler) waiting(j *jobState, retry time.Duration, why string) {
	s.mu.Lock()
	changed := j.state != StateWaiting
	s.mu.Unlock()
	if changed {
		s.logf("%s: รอ — %s", j.job.Name, why)
	}
	s.mu.Lock()
	j.waitWhy = why
	s.mu.Unlock()
	s.setState(j, StateWaiting)
	s.retryIn(j, retry)
}

// service runs one round of j if its target is (or can safely be made) the foreground window.
func (s *Scheduler) service(j *jobState, stop <-chan struct{}) {
	s.mu.Lock()
	job := j.job
	s.mu.Unlock()
	if job.UsesADB() {
		s.serviceADB(j, job, stop)
		return
	}
	guarded := !job.Unguarded
	switched := false
	if guarded {
		if !s.ensureTarget(j, job) {
			s.waiting(j, 500*time.Millisecond, "ไม่พบหน้าต่างเป้าหมาย "+job.Target.String())
			return
		}
		hwnd := s.hwndOf(j)
		// Policy (owner's decision, 2026-12-16): work in the background without disturbing the user. An unrelated
		// app in front means wait; focus moves only between our own active targets, or once from our own app window
		// within focusGrace after a run starts. Focus first, then click — the same for mouse and touch jobs.
		fg := s.os.ForegroundHWND()
		minimized := s.os.IsMinimized(hwnd)
		if fg != hwnd || minimized {
			if !s.mayTakeFocus(fg, j) {
				s.waiting(j, 500*time.Millisecond, s.blockedBy(fg, job))
				return
			}
			if !s.os.Activate(hwnd) || s.os.ForegroundHWND() != hwnd {
				s.waiting(j, 250*time.Millisecond, "ดึงหน้าต่างเป้าหมายขึ้นมาไม่ได้")
				return
			}
			s.mu.Lock()
			s.grace = time.Time{}
			s.mu.Unlock()
			switched = true
			if !s.clock.Sleep(settle, stop) {
				return
			}
		}
		if r, ok := s.os.ClientRect(hwnd); !ok || r.W() <= 0 || r.H() <= 0 {
			s.waiting(j, 500*time.Millisecond, "หน้าต่างเป้าหมายไม่มีพื้นที่ให้คลิก")
			return
		}
	}
	s.beginRound(j, switched)

	completed := s.runRound(j, job, stop)

	s.afterRound(j, job, completed)
}

// beginRound marks the job running (resyncing after a wait) and counts a late start.
func (s *Scheduler) beginRound(j *jobState, switched bool) {
	now := s.clock.Now()
	s.mu.Lock()
	if j.state != StateRunning { // coming back from waiting: resync instead of "catching up"
		s.setStateLocked(j, StateRunning, now)
		j.dueAt = now
	} else if j.rounds > 0 && now.Sub(j.dueAt) > lateAfter+map[bool]time.Duration{true: settle, false: 0}[switched] {
		// Only after a completed round: at Start dueAt predates window resolution/activation, so round one is not late.
		j.late++
	}
	s.mu.Unlock()
}

// afterRound schedules the next round (deadline based, never bursts to catch up).
func (s *Scheduler) afterRound(j *jobState, job model.Job, completed bool) {
	if job.TriggerValue() == model.TriggerOnce {
		s.afterRoundOnce(j, job, completed)
		return
	}
	delay, label := j.pacer.Next()
	if label != "" {
		s.logf("%s: %s +%.2fs", job.Name, label, delay.Seconds())
	}
	end := s.clock.Now()
	s.mu.Lock()
	if completed {
		j.rounds++
	}
	j.dueAt = j.dueAt.Add(delay)
	if j.dueAt.Before(end.Add(-delay)) { // fell behind (slow round / shared device): resync, never burst to catch up
		j.dueAt = end
	}
	j.nextDue, j.lastRun = j.dueAt, end
	s.mu.Unlock()
}

// afterRoundOnce advances a once-triggered burst: BurstGapMs between rounds, then the job stops by itself.
func (s *Scheduler) afterRoundOnce(j *jobState, job model.Job, completed bool) {
	s.mu.Lock()
	id := j.job.ID
	if !s.active[id] { // Stop/Toggle raced us: do not schedule anything
		s.mu.Unlock()
		return
	}
	end := s.clock.Now()
	if completed {
		j.rounds++
		s.pending[id]--
		if s.pending[id] <= 0 {
			delete(s.active, id)
			delete(s.pending, id)
			s.setStateLocked(j, StateStopped, end)
			s.mu.Unlock()
			s.logf("%s: จบชุด", job.Name)
			s.wake()
			return
		}
	}
	delay := time.Duration(job.Plan.BurstGapMs) * time.Millisecond
	if jit := job.Plan.JitterPct; jit > 0 {
		base := float64(job.Plan.BurstGapMs)
		delay = time.Duration(max(0, base*(1+(j.rng.Float64()*2-1)*float64(jit)/100)) * float64(time.Millisecond))
	}
	j.dueAt = end.Add(delay)
	j.nextDue, j.lastRun = j.dueAt, end
	s.mu.Unlock()
	s.wake()
}

// serviceADB runs one round on an Android emulator: no window, no focus, no cursor.
func (s *Scheduler) serviceADB(j *jobState, job model.Job, stop <-chan struct{}) {
	if s.adb == nil {
		s.waiting(j, 3*time.Second, "ยังไม่ได้ตั้งค่า adb")
		return
	}
	serial := job.Target.ADB
	s.mu.Lock()
	w, h, at := j.adbW, j.adbH, j.adbAt
	s.mu.Unlock()
	if w <= 0 || s.clock.Now().Sub(at) > 30*time.Second {
		nw, nh, err := s.adb.Size(serial)
		if err != nil {
			s.waiting(j, 3*time.Second, "อุปกรณ์ Android ไม่พร้อม — "+err.Error())
			return
		}
		w, h = nw, nh
		s.mu.Lock()
		j.adbW, j.adbH, j.adbAt, j.title, j.hwnd = w, h, s.clock.Now(), "Android "+serial, 0
		s.mu.Unlock()
	}
	s.beginRound(j, false)
	completed := s.runRoundADB(j, job, w, h, stop)
	s.afterRound(j, job, completed)
}

// blockedBy says, in one line, who is in front of the target and what to do about it.
func (s *Scheduler) blockedBy(fgHWND uintptr, job model.Job) string {
	fg := s.os.Foreground()
	if fgHWND == 0 || fg.HWND == 0 {
		return "ไม่มีหน้าต่างไหนอยู่หน้าสุด — คลิกที่ " + job.Target.String() + " ให้ขึ้นหน้าสุด"
	}
	if fg.PID == s.os.OwnPID() {
		return "หน้าต่างบอทอยู่หน้าสุด — บอทไม่แย่งโฟกัส (สลับกลับมาที่เป้าหมายแล้วทำงานต่อเอง)"
	}
	name := fg.Program
	if name == "" {
		name = fg.Title
	}
	return name + " อยู่หน้าสุด — บอทไม่แย่งโฟกัส (สลับกลับมาที่เป้าหมายแล้วทำงานต่อเอง)"
}

// needsFocus: every guarded job (mouse or touch) works with its target in front — the scheduler takes it there.
func needsFocus(job model.Job) bool { return !job.Unguarded }

// stepNeedsFocus is the per-step version of needsFocus.
func stepNeedsFocus(job model.Job, _ model.Step) bool { return needsFocus(job) }

func (s *Scheduler) hwndOf(j *jobState) uintptr {
	s.mu.Lock()
	defer s.mu.Unlock()
	return j.hwnd
}

// mayTakeFocus: we only ever move focus between OUR targets (or once, from our own window right after Start).
// An unrelated foreground app means the user is busy elsewhere: wait, never steal.
func (s *Scheduler) mayTakeFocus(fgHWND uintptr, j *jobState) bool {
	if fgHWND == 0 {
		return false
	}
	fg := s.os.Foreground()
	s.mu.Lock()
	defer s.mu.Unlock()
	if fg.PID == s.os.OwnPID() {
		return s.clock.Now().Before(s.grace)
	}
	for _, id := range s.order {
		k := s.jobs[id]
		if k != nil && k != j && s.active[id] && k.hwnd == fgHWND {
			return true
		}
	}
	return false
}

// ensureTarget resolves (and caches) the live window for j's target.
func (s *Scheduler) ensureTarget(j *jobState, job model.Job) bool {
	now := s.clock.Now()
	s.mu.Lock()
	cur, at := j.hwnd, j.resolvedAt
	s.mu.Unlock()
	if cur != 0 && now.Sub(at) < resolveEvery && s.os.IsWindow(cur) {
		return true
	}
	own, fg := s.os.OwnPID(), s.os.ForegroundHWND()
	mons := s.os.Monitors()
	s.mu.Lock()
	claimed := map[uintptr]bool{}
	for _, id := range s.order {
		if k := s.jobs[id]; k != j && k.job.Enabled && k.hwnd != 0 {
			claimed[k.hwnd] = true
		}
	}
	s.mu.Unlock()

	pick, ok := PickWindow(s.os.Windows(), mons, job.Target, own, claimed, fg, cur)
	if !ok {
		s.mu.Lock()
		j.hwnd, j.title = 0, ""
		s.mu.Unlock()
		return false
	}
	s.mu.Lock()
	j.hwnd, j.title, j.resolvedAt = pick.HWND, pick.Title, now
	s.mu.Unlock()
	return true
}

// ---------------------------------------------------------------- one round

func (s *Scheduler) runRound(j *jobState, job model.Job, stop <-chan struct{}) bool {
	guarded := !job.Unguarded
	hwnd := s.hwndOf(j)
	var client winapi.Rect
	if guarded {
		r, ok := s.os.ClientRect(hwnd)
		if !ok {
			return false
		}
		client = r
	}
	mons := s.os.Monitors()
	sleep := func(d time.Duration) bool { return s.clock.Sleep(d, stop) }
	for _, st := range job.Plan.Steps {
		if closed(stop) || (stepNeedsFocus(job, st) && s.os.ForegroundHWND() != hwnd) {
			s.releaseHeld()
			return false
		}
		err := s.step(j, job, st, client, mons, sleep, hwnd, stop)
		if err != nil {
			s.releaseHeld()
			if !errors.Is(err, errAbort) {
				s.fail(j, err)
			}
			return false
		}
	}
	return true
}

func (s *Scheduler) notify(j *jobState, a Action) {
	text := a.Text
	// A drag's Text already carries both points ("ลาก (x1,y1)→(x2,y2)"); its completion is reported as Kind "click"
	// (the UI shows it as a finished action), so the end position must not be appended again.
	if a.HasPos && a.Kind != "drag" && !strings.HasPrefix(a.Text, "ลาก (") {
		text += fmt.Sprintf(" (%d,%d)", a.X, a.Y)
	}
	s.mu.Lock()
	j.lastAction = text
	s.mu.Unlock()
	if s.opt.OnAction != nil {
		a.JobID = j.job.ID
		s.opt.OnAction(a)
	}
}

// aimTolerance: landing jitter is at most 3 px per axis (~4.3 px); anything beyond this means the cursor was moved.
const aimTolerance = 8

func (s *Scheduler) cursorOff(x, y int) bool {
	cx, cy := s.os.CursorPos()
	dx, dy := cx-x, cy-y
	return dx > aimTolerance || dx < -aimTolerance || dy > aimTolerance || dy < -aimTolerance
}

func inAnyMonitor(mons []winapi.Monitor, x, y int) bool {
	for _, m := range mons {
		if m.Rect.Contains(x, y) {
			return true
		}
	}
	return false
}

func (s *Scheduler) skip(j *jobState, why string, once bool) {
	s.mu.Lock()
	j.skipped++
	warn := !once || !j.warnedCursor
	if once {
		j.warnedCursor = true
	}
	s.mu.Unlock()
	if warn {
		s.logf("%s: ข้าม — %s", j.job.Name, why)
	}
}

func (s *Scheduler) setHeldKey(vk int, held bool) {
	s.mu.Lock()
	if held {
		s.heldKeys[vk] = true
	} else {
		delete(s.heldKeys, vk)
	}
	s.mu.Unlock()
}

func (s *Scheduler) step(j *jobState, job model.Job, st model.Step, client winapi.Rect, mons []winapi.Monitor,
	sleep human.Sleeper, hwnd uintptr, stop <-chan struct{}) error {
	switch st.Kind {
	case "click":
		if job.UsesTouch() {
			return s.tap(j, job, st, client, mons, sleep, hwnd)
		}
		return s.click(j, job, st, client, mons, sleep, hwnd)
	case "key", "hold":
		vk, _ := model.KeyToVK(st.Key)
		if err := s.os.Key(vk, true); err != nil {
			return err
		}
		s.setHeldKey(vk, true)
		kind := "key"
		text := "กด " + st.Key
		hold := j.style.KeyHold()
		if st.Kind == "hold" {
			kind, text, hold = "hold", "กดค้าง "+st.Key, time.Duration(st.Ms)*time.Millisecond
		}
		s.notify(j, Action{Kind: kind, Text: text})
		ok := sleep(hold) // interruptible: Stop cuts a hold short, the release below still runs
		if err := s.os.Key(vk, false); err != nil {
			return err
		}
		s.setHeldKey(vk, false)
		if !ok {
			return errAbort
		}
	case "wait":
		if !sleep(time.Duration(st.Ms) * time.Millisecond) {
			return errAbort
		}
	case "scroll":
		return s.scroll(j, job, st, client, sleep, hwnd, stop)
	case "drag":
		return s.drag(j, job, st, client, mons, sleep, hwnd)
	}
	return nil
}

func (s *Scheduler) click(j *jobState, job model.Job, st model.Step, client winapi.Rect, mons []winapi.Monitor,
	sleep human.Sleeper, hwnd uintptr) error {
	guarded := !job.Unguarded
	btn := st.ButtonOrLeft()
	var aimX, aimY int
	aimed := false
	if st.X != nil && st.Y != nil {
		x, y := *st.X, *st.Y
		if job.Space == model.SpaceWindow && guarded {
			x, y = x+client.L, y+client.T
		}
		switch {
		case guarded && !client.Contains(x, y):
			s.skip(j, fmt.Sprintf("จุด (%d,%d) อยู่นอกหน้าต่างเป้าหมาย", x, y), false)
			return nil
		case !inAnyMonitor(mons, x, y):
			s.skip(j, fmt.Sprintf("จุด (%d,%d) อยู่นอกจอที่ต่ออยู่", x, y), false)
			return nil
		}
		if cx, cy := s.os.CursorPos(); guarded && !client.Contains(cx, cy) {
			// The cursor comes from another program's window (focus just switched): jump, don't glide across screens.
			if err := j.style.Jump(s.os, x, y); err != nil {
				return err
			}
		} else {
			cont, err := j.style.MoveTo(s.os, sleep, x, y)
			if err != nil {
				return err
			}
			if !cont {
				return errAbort
			}
		}
		aimX, aimY, aimed = x, y, true
	} else if guarded {
		cx, cy := s.os.CursorPos()
		if !client.Contains(cx, cy) {
			s.skip(j, "เมาส์ไม่ได้อยู่ในหน้าต่างเป้าหมาย (คลิกตำแหน่งปัจจุบัน)", true)
			return nil
		}
	}
	if guarded && s.os.ForegroundHWND() != hwnd { // travel takes time: re-check before pressing
		return errAbort
	}
	if pre := j.style.PreClick(); pre > 0 && !sleep(pre) {
		return errAbort
	}
	if aimed && s.cursorOff(aimX, aimY) {
		// Something moved the cursor after we aimed (a game that recentres / drags it, or a hand on the mouse).
		// Pressing now would click the wrong thing, so re-aim once, and if it still isn't there, skip this click.
		if err := s.os.MoveTo(aimX, aimY); err != nil {
			return err
		}
		if s.cursorOff(aimX, aimY) {
			s.skip(j, "เคอร์เซอร์ไม่อยู่ที่จุดคลิก (ถูกเกมดึง หรือมีการขยับเมาส์) — ข้ามคลิกนี้แทนการคลิกผิดที่", true)
			s.notify(j, Action{Kind: "miss", X: aimX, Y: aimY, HasPos: true, Text: "ข้ามคลิก (เคอร์เซอร์ถูกดึง)"})
			return nil
		}
	}
	if err := s.os.MouseButton(btn, true); err != nil {
		return err
	}
	s.mu.Lock()
	s.heldButtons[btn] = true
	s.mu.Unlock()
	pressX, pressY := s.os.CursorPos() // where the press really happened (the cursor may move during the hold)
	ok := sleep(j.style.ClickHold())
	if err := s.os.MouseButton(btn, false); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.heldButtons, btn)
	j.clicks++
	j.clickTimes = append(j.clickTimes, s.clock.Now())
	if len(j.clickTimes) > 400 {
		j.clickTimes = j.clickTimes[len(j.clickTimes)-400:]
	}
	s.mu.Unlock()
	thai := map[string]string{"left": "ซ้าย", "right": "ขวา", "middle": "กลาง"}[btn]
	s.notify(j, Action{Kind: "click", X: pressX, Y: pressY, HasPos: true, Text: "คลิก" + thai, Button: btn})
	if !ok {
		return errAbort
	}
	return nil
}

// windowPoint turns a step's window-relative point into a screen pixel.
func windowPoint(client winapi.Rect, x, y int) (int, int) { return client.L + x, client.T + y }

// scroll turns the wheel with the cursor aimed at the game (at the step's point, else the middle of the window): the
// wheel goes to whatever is under the cursor, so a wheel step with the user's cursor elsewhere would scroll the wrong
// window. The cursor is put back afterwards.
func (s *Scheduler) scroll(j *jobState, job model.Job, st model.Step, client winapi.Rect, sleep human.Sleeper, hwnd uintptr, stop <-chan struct{}) error {
	guarded := !job.Unguarded
	dir, n := 1, st.Steps
	if n < 0 {
		dir, n = -1, -n
	}
	var homeX, homeY, aimX, aimY int
	aimed := false
	if guarded && (job.UsesTouch() || st.X != nil) {
		aimX, aimY = client.L+client.W()/2, client.T+client.H()/2
		if st.X != nil && st.Y != nil {
			aimX, aimY = windowPoint(client, *st.X, *st.Y)
		}
		if !client.Contains(aimX, aimY) {
			s.skip(j, fmt.Sprintf("จุดเลื่อนล้อ (%d,%d) อยู่นอกหน้าต่างเป้าหมาย", aimX, aimY), false)
			return nil
		}
		if s.os.UserButtonsDown() {
			s.skip(j, "ผู้ใช้กำลังกดเมาส์อยู่ — ให้ผู้ใช้ก่อน", true)
			return nil
		}
		homeX, homeY = s.os.CursorPos()
		if err := s.os.MoveTo(aimX, aimY); err != nil {
			return err
		}
		aimed = true
		if !sleep(30 * time.Millisecond) {
			return errAbort
		}
	}
	defer func() {
		if aimed {
			if cx, cy := s.os.CursorPos(); near(cx, cy, aimX, aimY) && !near(homeX, homeY, aimX, aimY) {
				_ = s.os.MoveTo(homeX, homeY)
			}
		}
	}()
	for i := 0; i < n; i++ {
		if closed(stop) || (guarded && s.os.ForegroundHWND() != hwnd) {
			return errAbort
		}
		if err := s.os.Wheel(dir); err != nil {
			return err
		}
		if i == 0 {
			s.notify(j, Action{Kind: "scroll", Text: fmt.Sprintf("เลื่อนล้อ %+d", st.Steps)})
		}
		if i < n-1 && !sleep(j.style.ScrollGap()) {
			return errAbort
		}
	}
	return nil
}

// emitDrag reports the pointer's progress to the UI/overlay (the trail line and the bot's arrow follow it).
func (s *Scheduler) emitDrag(jobID string, x0, y0, x, y int, done bool) {
	if s.opt.OnAction != nil {
		s.opt.OnAction(Action{JobID: jobID, Kind: "drag", X: x, Y: y, X0: x0, Y0: y0, HasPos: true, Done: done})
	}
}

// drag presses at the start point, moves to the end point over the step's duration and releases. Left drags use the
// bot's touch pointer; right drags (e.g. camera rotation in many games) need the real mouse, so the cursor is used and
// put back afterwards.
func (s *Scheduler) drag(j *jobState, job model.Job, st model.Step, client winapi.Rect, mons []winapi.Monitor, sleep human.Sleeper, hwnd uintptr) error {
	if st.X == nil || st.Y == nil || st.X2 == nil || st.Y2 == nil {
		s.skip(j, "ท่าลากไม่มีจุดเริ่ม/จุดจบ", true)
		return nil
	}
	x1, y1 := *st.X, *st.Y
	x2, y2 := *st.X2, *st.Y2
	if !job.Unguarded {
		x1, y1 = windowPoint(client, x1, y1)
		x2, y2 = windowPoint(client, x2, y2)
		if !client.Contains(x1, y1) || !client.Contains(x2, y2) {
			s.skip(j, "จุดลากอยู่นอกหน้าต่างเป้าหมาย", false)
			return nil
		}
	}
	if !inAnyMonitor(mons, x1, y1) || !inAnyMonitor(mons, x2, y2) {
		s.skip(j, "จุดลากอยู่นอกจอที่ต่ออยู่", false)
		return nil
	}
	if !job.Unguarded && s.os.RootWindowAt(x1, y1) != hwnd {
		s.skip(j, "มีหน้าต่างอื่นบังจุดเริ่มลาก", true)
		return nil
	}
	if s.os.UserButtonsDown() {
		s.skip(j, "ผู้ใช้กำลังกดเมาส์อยู่ — ให้ผู้ใช้ก่อน", true)
		return nil
	}
	btn := st.ButtonOrLeft()
	useTouch := job.UsesTouch() && btn == "left"
	homeX, homeY := s.os.CursorPos()
	dur := time.Duration(st.DragMs()) * time.Millisecond
	n := max(8, int(dur/(8*time.Millisecond))) // ~125 pointer updates per second: smooth
	each := dur / time.Duration(n)
	at := func(i int) (int, int) { // smoothstep: slow start, slow end, like a hand
		t := float64(i) / float64(n)
		t = t * t * (3 - 2*t)
		return x1 + int(float64(x2-x1)*t+0.5), y1 + int(float64(y2-y1)*t+0.5)
	}
	var err error
	aborted := false
	if useTouch {
		if err = s.os.TouchDown(x1, y1); err != nil {
			return err
		}
		s.mu.Lock()
		s.heldTouch = &[2]int{x1, y1}
		s.mu.Unlock()
		for i := 1; i <= n && err == nil; i++ {
			px, py := at(i)
			if err = s.os.TouchMove(px, py); err == nil {
				s.mu.Lock()
				s.heldTouch = &[2]int{px, py}
				s.mu.Unlock()
				if i%2 == 0 || i == n {
					s.emitDrag(job.ID, x1, y1, px, py, i == n)
				}
				if !sleep(each) {
					aborted = true
					break
				}
			}
		}
		if uerr := s.os.TouchUp(x2, y2); err == nil {
			err = uerr
		}
		s.mu.Lock()
		s.heldTouch = nil
		s.mu.Unlock()
	} else {
		if err = s.os.MoveTo(x1, y1); err != nil {
			return err
		}
		if !sleep(30 * time.Millisecond) {
			return errAbort
		}
		if err = s.os.MouseButton(btn, true); err != nil {
			return err
		}
		s.mu.Lock()
		s.heldButtons[btn] = true
		s.mu.Unlock()
		for i := 1; i <= n && err == nil; i++ {
			px, py := at(i)
			if err = s.os.MoveTo(px, py); err == nil {
				if i%2 == 0 || i == n {
					s.emitDrag(job.ID, x1, y1, px, py, i == n)
				}
				if !sleep(each) {
					aborted = true
					break
				}
			}
		}
		if uerr := s.os.MouseButton(btn, false); err == nil {
			err = uerr
		}
		s.mu.Lock()
		delete(s.heldButtons, btn)
		s.mu.Unlock()
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	j.clicks++
	j.clickTimes = append(j.clickTimes, s.clock.Now())
	if len(j.clickTimes) > 400 {
		j.clickTimes = j.clickTimes[len(j.clickTimes)-400:]
	}
	s.mu.Unlock()
	s.notify(j, Action{Kind: "click", X: x2, Y: y2, HasPos: true, Text: fmt.Sprintf("ลาก (%d,%d)→(%d,%d)", x1, y1, x2, y2), Button: btn})
	s.giveBack(homeX, homeY, x2, y2, sleep)
	if aborted {
		return errAbort
	}
	return nil
}

// tap is the touch version of click: the bot's own finger. It never reads or moves the user's cursor, and it only
// touches down when the target window is the one on top at that point (covered = skip, never tap another program).
func (s *Scheduler) tap(j *jobState, job model.Job, st model.Step, client winapi.Rect, mons []winapi.Monitor,
	sleep human.Sleeper, hwnd uintptr) error {
	if st.X == nil || st.Y == nil {
		s.skip(j, "ท่าคลิกนี้ไม่มีจุด (บอทไม่ใช้เมาส์จริง)", true)
		return nil
	}
	x, y := *st.X, *st.Y
	if job.Space == model.SpaceWindow {
		x, y = x+client.L, y+client.T
	}
	switch {
	case !client.Contains(x, y):
		s.skip(j, fmt.Sprintf("จุด (%d,%d) อยู่นอกหน้าต่างเป้าหมาย", x, y), false)
		return nil
	case !inAnyMonitor(mons, x, y):
		s.skip(j, fmt.Sprintf("จุด (%d,%d) อยู่นอกจอที่ต่ออยู่", x, y), false)
		return nil
	}
	if pre := j.style.PreClick(); pre > 0 && !sleep(pre) {
		return errAbort
	}
	if l, ok := j.style.(interface{ Landing(human.Point) human.Point }); ok {
		if p := l.Landing(human.Point{X: x, Y: y}); client.Contains(p.X, p.Y) {
			x, y = p.X, p.Y
		}
	}
	if top := s.os.RootWindowAt(x, y); top != hwnd {
		// Still something on top although the job just raised the window (an always-on-top window): try once more.
		s.os.Activate(hwnd)
		if !sleep(settle) {
			return errAbort
		}
		if top = s.os.RootWindowAt(x, y); top != hwnd {
			who := "หน้าต่างอื่น"
			for _, w := range s.os.Windows() {
				if w.HWND == top && w.Program != "" {
					who = w.Program
				}
			}
			why := who + " อยู่เหนือหน้าต่างเป้าหมาย (always-on-top?) — ดึงขึ้นมาไม่ได้"
			s.mu.Lock()
			j.blocked = why
			s.mu.Unlock()
			s.skip(j, why, true)
			return nil
		}
	}
	if s.os.UserButtonsDown() { // the user is clicking / dragging: never interrupt it
		s.skip(j, "ผู้ใช้กำลังกดเมาส์อยู่ — ให้ผู้ใช้ก่อน", true)
		return nil
	}
	s.mu.Lock()
	j.blocked = ""
	s.mu.Unlock()
	homeX, homeY := s.os.CursorPos() // where the user left their cursor
	if err := s.os.TouchDown(x, y); err != nil {
		return err
	}
	s.mu.Lock()
	s.heldTouch = &[2]int{x, y}
	s.mu.Unlock()
	ok := sleep(j.style.ClickHold())
	if err := s.os.TouchUp(x, y); err != nil {
		return err
	}
	s.giveBack(homeX, homeY, x, y, sleep)
	s.mu.Lock()
	s.heldTouch = nil
	j.clicks++
	j.clickTimes = append(j.clickTimes, s.clock.Now())
	if len(j.clickTimes) > 400 {
		j.clickTimes = j.clickTimes[len(j.clickTimes)-400:]
	}
	s.mu.Unlock()
	s.notify(j, Action{Kind: "click", X: x, Y: y, HasPos: true, Text: "แตะ", Button: "left"})
	if !ok {
		return errAbort
	}
	return nil
}

// A tap makes Windows park the system cursor on the tapped point (the game reads the cursor). The bot puts it back where
// the user left it right after the tap, so the mouse is not dragged around. (Focus is NOT handed back: the job keeps the
// target in front.)
const (
	giveBackT = 60 * time.Millisecond // minimum time after the tap before the cursor goes back (the game reads the click)
	nearPx    = 12
)

func near(ax, ay, bx, by int) bool {
	dx, dy := ax-bx, ay-by
	return dx > -nearPx && dx < nearPx && dy > -nearPx && dy < nearPx
}

func (s *Scheduler) giveBack(homeX, homeY, tapX, tapY int, sleep human.Sleeper) {
	if near(homeX, homeY, tapX, tapY) {
		return // the user's cursor was already there
	}
	start := s.clock.Now()
	for s.clock.Now().Sub(start) < giveBackT {
		if !sleep(time.Millisecond) {
			break
		}
	}
	if cx, cy := s.os.CursorPos(); near(cx, cy, tapX, tapY) { // still parked on the tap: put it back
		if err := s.os.MoveTo(homeX, homeY); err != nil {
			s.logf("restore cursor failed: %v", err)
		}
	} // otherwise the user moved it meanwhile: leave it alone
}

// ---------------------------------------------------------------- dry-run

// DryRun simulates d of wall time for the given jobs on a virtual clock and returns the input/focus timeline.
// Nothing real is sent. Each job gets a fake window; the run starts with focus on a fake "our app" window.
func DryRun(jobs []model.Job, d time.Duration, seed int64) ([]Event, error) {
	ev, _, err := DryRunFull(jobs, d, seed)
	return ev, err
}

// DryRunFull is DryRun plus the per-job statistics (clicks, late rounds, ...) of the simulated run.
func DryRunFull(jobs []model.Job, d time.Duration, seed int64) ([]Event, []JobStat, error) {
	s, sim, _ := NewSimWorld(jobs, seed)
	if err := s.RunVirtual(d); err != nil {
		return nil, nil, err
	}
	return sim.Snapshot(), s.Snapshot(), nil
}

// ---------------------------------------------------------------- Android (adb) rounds

func (s *Scheduler) runRoundADB(j *jobState, job model.Job, w, h int, stop <-chan struct{}) bool {
	serial := job.Target.ADB
	sleep := func(d time.Duration) bool { return s.clock.Sleep(d, stop) }
	inside := func(x, y int) bool { return x >= 0 && y >= 0 && x < w && y < h }
	count := func(kind string, x, y int, text string) {
		s.mu.Lock()
		j.clicks++
		j.clickTimes = append(j.clickTimes, s.clock.Now())
		if len(j.clickTimes) > 400 {
			j.clickTimes = j.clickTimes[len(j.clickTimes)-400:]
		}
		s.mu.Unlock()
		s.notify(j, Action{Kind: kind, X: x, Y: y, HasPos: true, Text: text, Device: true})
	}
	for _, st := range job.Plan.Steps {
		if closed(stop) {
			return false
		}
		var err error
		switch st.Kind {
		case "click":
			if st.X == nil || st.Y == nil || !inside(*st.X, *st.Y) {
				s.skip(j, fmt.Sprintf("จุดคลิกอยู่นอกหน้าจอ Android (%dx%d)", w, h), false)
				continue
			}
			if err = s.adb.Tap(serial, *st.X, *st.Y); err == nil {
				count("click", *st.X, *st.Y, "แตะ")
			}
		case "drag":
			if st.X == nil || st.Y == nil || st.X2 == nil || st.Y2 == nil || !inside(*st.X, *st.Y) || !inside(*st.X2, *st.Y2) {
				s.skip(j, fmt.Sprintf("จุดลากอยู่นอกหน้าจอ Android (%dx%d)", w, h), false)
				continue
			}
			if err = s.adb.Swipe(serial, *st.X, *st.Y, *st.X2, *st.Y2, st.DragMs()); err == nil {
				count("click", *st.X2, *st.Y2, fmt.Sprintf("ลาก (%d,%d)→(%d,%d)", *st.X, *st.Y, *st.X2, *st.Y2))
			}
		case "scroll":
			x, y := w/2, h/2
			if st.X != nil && st.Y != nil && inside(*st.X, *st.Y) {
				x, y = *st.X, *st.Y
			}
			dy := h * 12 / 100 * st.Steps // wheel up = finger moves down
			y2 := min(max(y+dy, 0), h-1)
			if err = s.adb.Swipe(serial, x, y, x, y2, 180); err == nil {
				s.notify(j, Action{Kind: "scroll", Text: fmt.Sprintf("เลื่อน %+d", st.Steps), Device: true})
			}
		case "key":
			code, ok := model.AndroidKey(st.Key)
			if !ok {
				s.skip(j, "ปุ่ม "+st.Key+" ใช้กับ Android ไม่ได้", true)
				continue
			}
			if err = s.adb.Key(serial, code); err == nil {
				s.notify(j, Action{Kind: "key", Text: "กด " + st.Key, Device: true})
			}
		case "hold":
			s.skip(j, "กดค้างใช้กับ Android ไม่ได้ (ใช้ท่าลากแทน)", true)
		case "wait":
			if !sleep(time.Duration(st.Ms) * time.Millisecond) {
				return false
			}
		}
		if err != nil {
			s.mu.Lock()
			j.adbAt = time.Time{} // re-check the device next round
			s.mu.Unlock()
			s.logf("%s: คำสั่ง Android ไม่สำเร็จ — %v", job.Name, err)
			return false
		}
	}
	return true
}
