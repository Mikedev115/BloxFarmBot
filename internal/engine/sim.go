package engine

import (
	"fmt"
	"sync"

	"bloxfarmbot/internal/model"
	"bloxfarmbot/internal/winapi"
)

const (
	SimOwnHWND  uintptr = 1   // "our app" window; focus starts here, like pressing Start in the UI
	SimFirstJob uintptr = 100 // job i's fake window is SimFirstJob+i
)

func buildWorld(jobs []model.Job, seed int64, clk Clock) (*Scheduler, *SimOS) {
	sim := NewSimOS(clk)
	sim.Wins = append(sim.Wins, SimWindow{
		Window: winapi.Window{HWND: SimOwnHWND, PID: sim.Pid, Title: "BloxFarmBot", Program: "bloxfarmbot.exe"},
		Client: winapi.Rect{L: 0, T: 0, R: 800, B: 600}})
	sim.Fg = SimOwnHWND
	for i, j := range jobs {
		title := j.Target.Title
		if title == "" {
			title = fmt.Sprintf("app-%d", i+1)
		}
		l := 100 + i*1000 // side by side, never overlapping (two programs on one screen)
		sim.Wins = append(sim.Wins, SimWindow{
			Window: winapi.Window{HWND: SimFirstJob + uintptr(i), PID: uint32(5000 + i), Title: title,
				Program: j.Target.Program, Rect: winapi.Rect{L: l, T: 100, R: l + 900, B: 700}},
			Client: winapi.Rect{L: l + 8, T: 130, R: l + 892, B: 692}})
	}
	s := New(Options{OS: sim, Clock: clk, Seed: seed})
	s.SetJobs(jobs)
	return s, sim
}

// NewSimWorld: scheduler + fake desktop on a virtual clock (instant, deterministic). One fake window per job.
func NewSimWorld(jobs []model.Job, seed int64) (*Scheduler, *SimOS, *VirtualClock) {
	vc := NewVirtualClock()
	s, sim := buildWorld(jobs, seed, vc)
	return s, sim, vc
}

// NewSimWorldReal: same fake desktop but on the real clock, for goroutine / Stop() tests.
func NewSimWorldReal(jobs []model.Job, seed int64) (*Scheduler, *SimOS) {
	return buildWorld(jobs, seed, RealClock{})
}

// SimADB is a fake Android device for tests: it records what the bot sent.
type SimADB struct {
	mu     sync.Mutex
	W, H   int
	Err    error // returned by Tap/Swipe/Key while set
	SizeEr error
	Events []string
}

func (a *SimADB) rec(f string, args ...any) {
	a.mu.Lock()
	a.Events = append(a.Events, fmt.Sprintf(f, args...))
	a.mu.Unlock()
}
func (a *SimADB) Snapshot() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.Events...)
}
func (a *SimADB) Size(string) (int, int, error) {
	if a.SizeEr != nil {
		return 0, 0, a.SizeEr
	}
	return a.W, a.H, nil
}
func (a *SimADB) Tap(_ string, x, y int) error {
	if a.Err != nil {
		return a.Err
	}
	a.rec("tap %d %d", x, y)
	return nil
}
func (a *SimADB) Swipe(_ string, x1, y1, x2, y2, ms int) error {
	if a.Err != nil {
		return a.Err
	}
	a.rec("swipe %d %d %d %d %d", x1, y1, x2, y2, ms)
	return nil
}
func (a *SimADB) Key(_ string, code int) error {
	if a.Err != nil {
		return a.Err
	}
	a.rec("key %d", code)
	return nil
}
