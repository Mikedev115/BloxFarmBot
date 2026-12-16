package engine

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

	"bloxfarmbot/internal/model"
	"bloxfarmbot/internal/winapi"
)

func mkJob(id, prog string, mut func(*model.Job)) model.Job {
	j := model.DefaultJob(id, "Job "+id, "#fff")
	j.Target = model.Target{Program: prog}
	j.Humanness, j.Speed = 0, 1    // direct style: exact timings
	j.Pointer = model.PointerMouse // most tests exercise the real-mouse path; touch has its own tests below
	j.Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(10), Y: model.Ptr(20)}}
	j.Plan.IntervalMs = 100
	if mut != nil {
		mut(&j)
	}
	return j
}

func newRand(seed int64) *rand.Rand { return rand.New(rand.NewSource(seed)) }

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func times(ev []Event, kind string) []float64 {
	var out []float64
	for _, e := range ev {
		if e.Kind == kind {
			out = append(out, ms(e.T))
		}
	}
	return out
}

func gaps(ts []float64) []int {
	var g []int
	for i := 1; i < len(ts); i++ {
		g = append(g, int(math.Round(ts[i]-ts[i-1])))
	}
	return g
}

func countBetween(ev []Event, from, to float64, kinds ...string) int {
	n := 0
	for _, e := range ev {
		if t := ms(e.T); t >= from && t < to {
			for _, k := range kinds {
				if e.Kind == k {
					n++
				}
			}
		}
	}
	return n
}

func run(t *testing.T, jobs []model.Job, d time.Duration, setup func(*SimOS, *VirtualClock)) ([]Event, *Scheduler, *SimOS) {
	t.Helper()
	s, sim, vc := NewSimWorld(jobs, 7)
	if setup != nil {
		setup(sim, vc)
	}
	if err := s.RunVirtual(d); err != nil {
		t.Fatal(err)
	}
	return sim.Snapshot(), s, sim
}

// ------------------------------------------------------------------ pacing (virtual clock)

func TestIntervalTimeline(t *testing.T) {
	j := mkJob("a", "a.exe", func(j *model.Job) { j.Plan.IntervalMs = 200 })
	ev, _, _ := run(t, []model.Job{j}, 1500*time.Millisecond, nil)
	d := times(ev, "down")
	if len(d) != 8 {
		t.Fatalf("expected 8 clicks in 1.5s, got %d", len(d))
	}
	for _, g := range gaps(d[1:]) { // first click is delayed by the one-off focus switch
		if g != 200 {
			t.Fatalf("gap %d != 200: %v", g, gaps(d))
		}
	}
}

func TestBurstThenInterval(t *testing.T) {
	j := mkJob("a", "a.exe", func(j *model.Job) { j.Plan.IntervalMs, j.Plan.BurstCount, j.Plan.BurstGapMs = 500, 3, 40 })
	ev, _, _ := run(t, []model.Job{j}, 1300*time.Millisecond, nil)
	g := gaps(times(ev, "down")[1:])
	want := []int{40, 500, 40, 40, 500}
	if len(g) < len(want) || !reflect.DeepEqual(g[:len(want)], want) {
		t.Fatalf("burst gaps %v, want prefix %v", g, want)
	}
}

func TestJitterBoundsAndDeterminism(t *testing.T) {
	j := mkJob("a", "a.exe", func(j *model.Job) { j.Plan.IntervalMs, j.Plan.JitterPct = 1000, 20 })
	a, _ := DryRun([]model.Job{j}, 30*time.Second, 7)
	b, _ := DryRun([]model.Job{j}, 30*time.Second, 7)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same seed must replay identically")
	}
	d := times(a, "down")
	lo, hi := 1e9, 0.0
	for i := 2; i < len(d); i++ {
		g := d[i] - d[i-1]
		if g < 800-1 || g > 1200+1 {
			t.Fatalf("gap %.1f outside +-20%%", g)
		}
		lo, hi = math.Min(lo, g), math.Max(hi, g)
	}
	if hi-lo < 50 {
		t.Fatalf("jitter not applied, spread %.1f", hi-lo)
	}
}

func TestPausesAppear(t *testing.T) {
	j := mkJob("a", "a.exe", func(j *model.Job) {
		j.Plan.IntervalMs, j.Plan.PausesEnabled = 100, true
		j.Plan.ShortEvery, j.Plan.ShortMs, j.Plan.LongEvery, j.Plan.LongS = [2]int{2, 2}, [2]int{300, 300}, [2]int{10, 10}, [2]int{2, 2}
	})
	ev, _, _ := run(t, []model.Job{j}, 6*time.Second, nil)
	var short, long bool
	for _, g := range gaps(times(ev, "down")[1:]) {
		short = short || g == 400
		long = long || g == 2100
	}
	if !short || !long {
		t.Fatalf("expected a 400ms short pause and a 2100ms long pause (short=%v long=%v)", short, long)
	}
}

// ------------------------------------------------------------------ coordinates

func TestWindowSpaceCoordinatesFollowTheWindow(t *testing.T) {
	ev, _, sim := run(t, []model.Job{mkJob("a", "a.exe", nil)}, 300*time.Millisecond, nil)
	client := sim.Wins[1].Client
	for _, e := range ev {
		if e.Kind == "move" {
			if e.A != client.L+10 || e.B != client.T+20 {
				t.Fatalf("move to (%d,%d), want client origin + (10,20) = (%d,%d)", e.A, e.B, client.L+10, client.T+20)
			}
			return
		}
	}
	t.Fatal("no move recorded")
}

// A job that targets a program is ALWAYS window-relative, even if an old settings file says "screen": moving the game
// to another monitor must never leave the click points outside it.
func TestTargetedJobIgnoresScreenSpace(t *testing.T) {
	j := mkJob("a", "a.exe", func(j *model.Job) {
		j.Space = model.SpaceScreen
		j.Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(300), Y: model.Ptr(300)}}
	})
	ev, _, _ := run(t, []model.Job{j}, 300*time.Millisecond, nil)
	found := false
	for _, e := range ev {
		if e.Kind == "down" {
			found = true
			if e.A < 408-5 || e.A > 408+5 || e.B < 430-5 || e.B > 430+5 { // client origin (108,130) + (300,300)
				t.Fatalf("clicked at (%d,%d): the point must be relative to the window", e.A, e.B)
			}
		}
	}
	if !found {
		t.Fatal("no click")
	}
}

func TestOutOfWindowAndOffscreenSkipped(t *testing.T) {
	j := mkJob("a", "a.exe", func(j *model.Job) {
		j.Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(5000), Y: model.Ptr(5000)}, {Kind: "click", X: model.Ptr(10), Y: model.Ptr(10)}}
	})
	ev, s, _ := run(t, []model.Job{j}, 500*time.Millisecond, nil)
	st := s.Snapshot()[0]
	if st.Skipped == 0 || st.Clicks == 0 || len(times(ev, "down")) != st.Clicks {
		t.Fatalf("skipped=%d clicks=%d downs=%d", st.Skipped, st.Clicks, len(times(ev, "down")))
	}
}

func TestClickAtCursorOnlyInsideTargetWindow(t *testing.T) {
	j := mkJob("a", "a.exe", func(j *model.Job) { j.Plan.Steps = []model.Step{{Kind: "click"}} })
	// cursor parked over some other app: must not click there
	ev, s, _ := run(t, []model.Job{j}, 400*time.Millisecond, func(sim *SimOS, _ *VirtualClock) { sim.Cursor = [2]int{2000, 1500} })
	if len(times(ev, "down")) != 0 || s.Snapshot()[0].Skipped == 0 {
		t.Fatal("cursor outside the target window: nothing may be clicked")
	}
	ev, _, _ = run(t, []model.Job{j}, 400*time.Millisecond, func(sim *SimOS, _ *VirtualClock) { sim.Cursor = [2]int{400, 300} })
	if len(times(ev, "down")) == 0 {
		t.Fatal("cursor inside the target window: should click")
	}
}

// ------------------------------------------------------------------ two programs at once

func TestTwoJobsTimeSliceAndAlternateFocus(t *testing.T) {
	a := mkJob("a", "a.exe", nil)
	b := mkJob("b", "b.exe", nil)
	ev, s, _ := run(t, []model.Job{a, b}, 2*time.Second, nil)
	var seq []string
	for _, e := range ev {
		if e.Kind == "activate" {
			seq = append(seq, e.S)
		}
	}
	if len(seq) < 8 {
		t.Fatalf("expected the scheduler to alternate focus many times, got %v", seq)
	}
	for i := 1; i < len(seq); i++ {
		if seq[i] == seq[i-1] {
			t.Fatalf("focus must alternate between the two programs: %v", seq)
		}
	}
	st := s.Snapshot()
	for _, x := range st {
		if x.Clicks < 15 || x.State != StateStopped {
			t.Fatalf("each job should click ~20x in 2s: %+v", st)
		}
	}
	if d := st[0].Clicks - st[1].Clicks; d < -2 || d > 2 {
		t.Fatalf("equal jobs should get an equal share: %+v", st)
	}
	// the right window received the right clicks: every click is preceded by activate of its own window
	var cur string
	for _, e := range ev {
		if e.Kind == "activate" {
			cur = e.S
		}
		if e.Kind == "move" && cur == "app-1" && (e.A < 108 || e.A > 992) {
			t.Fatalf("job a clicked outside its window: %v", e)
		}
	}
}

func TestCursorJumpsBetweenProgramsInsteadOfGliding(t *testing.T) {
	human := func(j *model.Job) { j.Humanness, j.Speed = 1, 1 } // full human style: long Bezier glides inside one window
	ev, s, _ := run(t, []model.Job{mkJob("a", "a.exe", human), mkJob("b", "b.exe", human)}, 3*time.Second, nil)
	switches, moves := 0, 0
	for i, e := range ev {
		if e.Kind != "activate" || e.A == int(SimOwnHWND) { // skip hand-backs to our own window
			continue
		}
		switches++
		for _, n := range ev[i+1:] { // moves between this focus switch and the next click
			if n.Kind == "down" {
				break
			}
			if n.Kind == "move" {
				moves++
			}
		}
	}
	if switches < 6 {
		t.Fatalf("expected many focus switches, got %d", switches)
	}
	if moves != switches {
		t.Fatalf("each focus switch must be followed by exactly ONE jump move, got %d moves for %d switches", moves, switches)
	}
	for _, st := range s.Snapshot() {
		if st.Clicks < 10 {
			t.Fatalf("with jumps both jobs keep a decent rate: %+v", st)
		}
	}
}

func TestNeverClicksWhenTheCursorWasPulledAway(t *testing.T) {
	// A game that keeps dragging the cursor 60 px away: every aim fails verification, so nothing may be clicked.
	ev, s, _ := run(t, []model.Job{mkJob("a", "a.exe", nil)}, time.Second, func(sim *SimOS, _ *VirtualClock) {
		sim.Drift, sim.DriftBudget = [2]int{60, 0}, -1
	})
	if n := len(times(ev, "down")); n != 0 {
		t.Fatalf("clicked %d times at the wrong place", n)
	}
	if st := s.Snapshot()[0]; st.Skipped == 0 || st.Clicks != 0 {
		t.Fatalf("misaimed clicks must be counted as skipped: %+v", st)
	}
}

func TestOneOffCursorPullIsCorrectedByReaiming(t *testing.T) {
	ev, s, sim := run(t, []model.Job{mkJob("a", "a.exe", nil)}, time.Second, func(sim *SimOS, _ *VirtualClock) {
		sim.Drift, sim.DriftBudget = [2]int{60, 0}, 1 // only the very first move is pulled away
	})
	client := sim.Wins[1].Client
	wantX, wantY := client.L+10, client.T+20
	if s.Snapshot()[0].Clicks < 3 {
		t.Fatalf("after one correction clicking must go on: %+v", s.Snapshot()[0])
	}
	for _, e := range ev {
		if e.Kind == "down" && (e.A != wantX || e.B != wantY) {
			t.Fatalf("a click landed at (%d,%d), want (%d,%d)", e.A, e.B, wantX, wantY)
		}
	}
}

func TestSharedDeviceShowsLateRounds(t *testing.T) {
	jobs := []model.Job{
		mkJob("a", "a.exe", func(j *model.Job) { j.Plan.IntervalMs = 20 }),
		mkJob("b", "b.exe", func(j *model.Job) { j.Plan.IntervalMs = 20 }),
	}
	_, s, _ := run(t, jobs, 2*time.Second, nil)
	late := 0
	for _, st := range s.Snapshot() {
		late += st.Late
	}
	if late == 0 {
		t.Fatal("two 50/s jobs cannot both keep up (each switch costs ~30ms): late rounds must be reported")
	}
}

func TestFirstRoundIsNotLate(t *testing.T) {
	j := mkJob("a", "a.exe", nil)
	_, s, _ := run(t, []model.Job{j}, 1*time.Second, nil)
	st := s.Snapshot()[0]
	if st.Late != 0 {
		t.Fatalf("first round after Start must not be counted late: Late=%d Rounds=%d", st.Late, st.Rounds)
	}
	if st.Rounds < 5 {
		t.Fatalf("expected at least 5 rounds in 1s at 100 ms interval, got %d", st.Rounds)
	}
}

// Three jobs start together: the third one's first round begins after two focus switches (3x settle = 90 ms after
// Start), which used to pass the late threshold.
func TestFirstRoundOfEveryJobIsNotLate(t *testing.T) {
	jobs := make([]model.Job, 3)
	for i, id := range []string{"a", "b", "c"} {
		jobs[i] = mkJob(id, id+".exe", func(j *model.Job) { j.Plan.IntervalMs = 1000 })
	}
	_, s, _ := run(t, jobs, 500*time.Millisecond, nil)
	for _, st := range s.Snapshot() {
		if st.Late != 0 || st.Rounds != 1 {
			t.Fatalf("first round of job %s: Late=%d Rounds=%d, want 0 and 1", st.ID, st.Late, st.Rounds)
		}
	}
}

func TestSameProgramTwoWindowsPickedByMonitor(t *testing.T) {
	j := mkJob("a", "game.exe", func(j *model.Job) { j.Target.Monitor = model.Ptr(1) })
	s, sim, vc := NewSimWorld([]model.Job{j}, 1)
	sim.Mons = []winapi.Monitor{
		{Index: 0, Rect: winapi.Rect{L: 0, T: 0, R: 1920, B: 1080}, Primary: true},
		{Index: 1, Rect: winapi.Rect{L: 1920, T: 0, R: 3840, B: 1080}},
	}
	sim.Wins = append(sim.Wins, SimWindow{
		Window: winapi.Window{HWND: 200, PID: 6000, Title: "Game", Program: "game.exe", Rect: winapi.Rect{L: 2000, T: 100, R: 2900, B: 700}},
		Client: winapi.Rect{L: 2008, T: 130, R: 2892, B: 692}})
	sim.Wins[1].Window.Title, sim.Wins[1].Window.Program = "Game", "game.exe" // the one on monitor 0
	_ = vc
	if err := s.RunVirtual(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	var activated string
	for _, e := range sim.Snapshot() {
		if e.Kind == "activate" && e.A != int(SimOwnHWND) { // skip hand-backs to our own window
			activated = e.S
			if e.A != 200 {
				t.Fatalf("job pinned to monitor 2 must use the window on monitor 2 (hwnd 200), got hwnd %d", e.A)
			}
		}
	}
	if activated == "" {
		t.Fatal("no activation")
	}
}

func TestTwoJobsNeverShareOneWindow(t *testing.T) {
	a, b := mkJob("a", "game.exe", nil), mkJob("b", "game.exe", nil)
	s, sim, _ := NewSimWorld([]model.Job{a, b}, 1) // buildWorld made 2 windows with the same program
	if err := s.RunVirtual(time.Second); err != nil {
		t.Fatal(err)
	}
	seen := map[int]bool{}
	for _, e := range sim.Snapshot() {
		if e.Kind == "activate" && e.A != int(SimOwnHWND) { // skip hand-backs to our own window
			seen[e.A] = true
		}
	}
	if len(seen) != 2 {
		t.Fatalf("two jobs on the same program need two distinct windows, activated %v", seen)
	}
}

// ------------------------------------------------------------------ focus borrowing

func unrelated(sim *SimOS) {
	sim.Wins = append(sim.Wins, SimWindow{
		Window: winapi.Window{HWND: 999, PID: 7777, Title: "Browser", Program: "chrome.exe", Rect: winapi.Rect{L: 0, T: 0, R: 1000, B: 800}},
		Client: winapi.Rect{L: 0, T: 0, R: 1000, B: 800}})
}

// An unrelated app in front when a round is due: the round summons the target window, works, and hands focus back.
func TestBorrowsFocusFromUnrelatedAppAndHandsItBack(t *testing.T) {
	j := mkJob("a", "a.exe", func(j *model.Job) {
		j.Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(10), Y: model.Ptr(20)}, {Kind: "key", Key: "e"}}
	})
	s, sim, vc := NewSimWorld([]model.Job{j}, 7)
	unrelated(sim)
	sim.Fg = 999 // the user is in the browser when the job starts
	var mid JobStat
	vc.At(500*time.Millisecond, func() { mid = s.Snapshot()[0] })
	if err := s.RunVirtual(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	ev := sim.Snapshot()
	if n := countBetween(ev, 0, 2000, "down"); n == 0 {
		t.Fatal("the job must click while another app was in front")
	}
	// Focus is always handed back: a borrow is target -> work -> user's window, never two borrows in a row, and no
	// input (click or key) is sent while the user's window holds focus.
	cur := "browser"
	targetActs, backActs := 0, 0
	for _, e := range ev {
		switch e.Kind {
		case "activate":
			switch e.A {
			case 999:
				if cur != "target" {
					t.Fatalf("handed focus back without having borrowed it: %v", e)
				}
				cur, backActs = "browser", backActs+1
			case int(SimFirstJob):
				if cur == "target" {
					t.Fatalf("two target activations in a row: %v", e)
				}
				cur, targetActs = "target", targetActs+1
			}
		case "down", "key_down":
			if cur != "target" {
				t.Fatalf("sent input while the user's app had focus: %v", e)
			}
		}
	}
	if targetActs < 4 || targetActs != backActs {
		t.Fatalf("every summon must end with a hand-back: target activates %d, hand-backs %d", targetActs, backActs)
	}
	if sim.Fg != 999 {
		t.Fatalf("foreground must be handed back to the user's app, got %d", sim.Fg)
	}
	if mid.State != StateRunning || mid.WaitReason != "" {
		t.Fatalf("job must work, not wait: %+v", mid)
	}
}

// The user switches to another app mid-run: the job keeps doing its rounds and leaves the user's window focused.
func TestKeepsWorkingAfterUserSwitchesToAnotherApp(t *testing.T) {
	ev, _, sim := run(t, []model.Job{mkJob("a", "a.exe", nil)}, 2*time.Second, func(sim *SimOS, vc *VirtualClock) {
		unrelated(sim)
		vc.At(500*time.Millisecond, func() { sim.SetForeground(999) })
	})
	if n := countBetween(ev, 0, 500, "down"); n == 0 {
		t.Fatal("must click while the target is in front")
	}
	if n := countBetween(ev, 500, 2000, "down"); n == 0 {
		t.Fatal("must keep clicking after the user switches to another app")
	}
	if n := countBetween(ev, 500, 2000, "activate"); n == 0 {
		t.Fatal("must summon the target window for its rounds")
	}
	if sim.Fg != 999 {
		t.Fatalf("foreground must be handed back to the user's app, got %d", sim.Fg)
	}
}

// The user goes back to our own window: the job still works and always hands focus back to that window.
func TestWorksAfterUserGoesBackToOurWindow(t *testing.T) {
	ev, _, sim := run(t, []model.Job{mkJob("a", "a.exe", nil)}, 3*time.Second, func(sim *SimOS, vc *VirtualClock) {
		vc.At(1*time.Second, func() { sim.SetForeground(SimOwnHWND) })
	})
	if n := countBetween(ev, 1000, 3000, "down"); n == 0 {
		t.Fatal("job must keep working after the user returns to our window")
	}
	if sim.Fg != SimOwnHWND {
		t.Fatalf("foreground must be handed back to our window, got %d", sim.Fg)
	}
}

// When the user is already on the target window, no focus switching happens at all.
func TestNoFocusSwitchWhenTargetIsAlreadyInFront(t *testing.T) {
	ev, s, sim := run(t, []model.Job{mkJob("a", "a.exe", nil)}, time.Second, func(sim *SimOS, _ *VirtualClock) {
		sim.Fg = SimFirstJob
	})
	if n := len(times(ev, "activate")); n != 0 {
		t.Fatalf("target already in front: no activate needed, got %d", n)
	}
	if sim.Fg != SimFirstJob {
		t.Fatalf("foreground = %d", sim.Fg)
	}
	if st := s.Snapshot()[0]; st.Clicks < 5 {
		t.Fatalf("must keep clicking: %+v", st)
	}
}

// A minimized target is restored for its round, then put back on the taskbar and the user's window gets focus back.
func TestMinimizedTargetIsSummonedAndPutBack(t *testing.T) {
	s, sim, _ := NewSimWorld([]model.Job{mkJob("a", "a.exe", nil)}, 7)
	unrelated(sim)
	sim.Fg = 999
	sim.Minimized[SimFirstJob] = true
	if err := s.RunVirtual(500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	ev := sim.Snapshot()
	if countBetween(ev, 0, 500, "restore") == 0 {
		t.Fatal("the minimized target must be restored for the round")
	}
	if countBetween(ev, 0, 500, "minimize") == 0 {
		t.Fatal("the target must go back to the taskbar after the round")
	}
	if countBetween(ev, 0, 500, "down") == 0 {
		t.Fatal("the round must run while the target is summoned")
	}
	if !sim.IsMinimized(SimFirstJob) {
		t.Fatal("target must end minimized again")
	}
	if sim.Fg != 999 {
		t.Fatalf("focus must go back to the user's app, got %d", sim.Fg)
	}
}

func TestFocusRefusedMeansNoInput(t *testing.T) {
	ev, s, _ := run(t, []model.Job{mkJob("a", "a.exe", nil)}, time.Second, func(sim *SimOS, _ *VirtualClock) {
		sim.NoActivate[SimFirstJob] = true
	})
	if n := countBetween(ev, 0, 1e9, "down", "move"); n != 0 {
		t.Fatalf("window refused focus: no input allowed, got %d", n)
	}
	if st := s.Snapshot()[0]; st.State != StateStopped {
		t.Fatalf("%+v", st)
	}
}

func TestMissingTargetWaitsThenFindsIt(t *testing.T) {
	j := mkJob("a", "a.exe", nil)
	s, sim, vc := NewSimWorld([]model.Job{j}, 1)
	hidden := sim.Wins[1]
	sim.Wins = sim.Wins[:1] // target program not running yet
	vc.At(800*time.Millisecond, func() { sim.mu.Lock(); sim.Wins = append(sim.Wins, hidden); sim.mu.Unlock() })
	if err := s.RunVirtual(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	ev := sim.Snapshot()
	if countBetween(ev, 0, 800, "down", "move") != 0 {
		t.Fatal("nothing may be sent before the program exists")
	}
	if countBetween(ev, 800, 2000, "down") < 3 {
		t.Fatal("must start once the program appears")
	}
}

func TestUnguardedJobSendsToWhateverIsInFront(t *testing.T) {
	j := mkJob("a", "", func(j *model.Job) {
		j.Target, j.Unguarded, j.Space = model.Target{}, true, model.SpaceScreen
		j.Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(400), Y: model.Ptr(400)}}
	})
	ev, _, _ := run(t, []model.Job{j}, 500*time.Millisecond, nil)
	if len(times(ev, "down")) < 3 || countBetween(ev, 0, 1e9, "activate") != 0 {
		t.Fatal("unguarded job clicks immediately and never touches focus")
	}
}

// ------------------------------------------------------------------ real clock: Stop, errors, live edits

func waitFor(cond func() bool) bool {
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return true
		}
	}
	return false
}

func startReal(t *testing.T, jobs []model.Job) (*Scheduler, *SimOS) {
	t.Helper()
	s, sim := NewSimWorldReal(jobs, 3)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s, sim
}

func TestStopReleasesHeldKeyQuickly(t *testing.T) {
	j := mkJob("a", "a.exe", func(j *model.Job) { j.Plan.Steps = []model.Step{{Kind: "hold", Key: "w", Ms: 5000}} })
	s, sim := startReal(t, []model.Job{j})
	if !waitFor(func() bool { sim.mu.Lock(); defer sim.mu.Unlock(); return sim.Down[0x57] == 1 }) {
		t.Fatal("key never went down")
	}
	t0 := time.Now()
	s.Stop()
	if time.Since(t0) > time.Second {
		t.Fatalf("Stop waited %v: a 5s hold must be cut short", time.Since(t0))
	}
	sim.mu.Lock()
	defer sim.mu.Unlock()
	if sim.Down[0x57] != 0 {
		t.Fatal("W is still held after Stop")
	}
	if s.Running() {
		t.Fatal("still running")
	}
}

func TestStopAtAnyMomentNeverLeavesAButtonOrKeyDown(t *testing.T) {
	human := func(j *model.Job) { j.Humanness, j.Speed = 1, 1 } // click holds of 35-95 ms: plenty of "mid-press" moments
	jobs := []model.Job{mkJob("a", "a.exe", func(j *model.Job) {
		human(j)
		j.Plan.IntervalMs = 5
		j.Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(10), Y: model.Ptr(20)}, {Kind: "key", Key: "e"}, {Kind: "hold", Key: "w", Ms: 60}}
	})}
	for i := 0; i < 40; i++ {
		s, sim := NewSimWorldReal(jobs, int64(i+1))
		if err := s.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(15+i*4) * time.Millisecond) // a different moment each round
		s.Stop()
		sim.mu.Lock()
		btn, w, e := sim.Buttons["left"], sim.Down[0x57], sim.Down[0x45]
		sim.mu.Unlock()
		if btn != 0 || w != 0 || e != 0 {
			t.Fatalf("round %d: left=%d W=%d E=%d still down after Stop", i, btn, w, e)
		}
		if s.Running() {
			t.Fatalf("round %d: still running", i)
		}
	}
}

func TestInputErrorStopsAndReports(t *testing.T) {
	s, sim := startReal(t, []model.Job{mkJob("a", "a.exe", nil)})
	waitFor(func() bool { return s.Snapshot()[0].Clicks >= 2 })
	sim.mu.Lock()
	sim.FailInput = errors.New("boom")
	sim.mu.Unlock()
	if !waitFor(func() bool { return !s.Running() }) {
		t.Fatal("must stop after an input error")
	}
	if st := s.Snapshot()[0]; st.Error == "" {
		t.Fatalf("error must be reported: %+v", st)
	}
	sim.mu.Lock()
	defer sim.mu.Unlock()
	if sim.Buttons["left"] != 0 {
		t.Fatal("button left pressed after error")
	}
}

func TestLiveEditsApplyWithoutRestart(t *testing.T) {
	a := mkJob("a", "a.exe", nil)
	s, sim := startReal(t, []model.Job{a})
	if !waitFor(func() bool { return s.Snapshot()[0].Clicks >= 3 }) {
		t.Fatal("no clicks")
	}
	a.Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(77), Y: model.Ptr(88)}}
	s.SetJobs([]model.Job{a})
	client := sim.Wins[1].Client
	if !waitFor(func() bool {
		for _, e := range sim.Snapshot() {
			if e.Kind == "move" && e.A == client.L+77 && e.B == client.T+88 {
				return true
			}
		}
		return false
	}) {
		t.Fatal("edited step never ran")
	}
	// disabling stops that job; enabling a second one starts it
	b := mkJob("b", "b.exe", nil)
	a.Enabled = false
	s.SetJobs([]model.Job{a, b})
	s2, sim2 := sim, sim
	_, _ = s2, sim2
	if !waitFor(func() bool { st := s.Snapshot(); return len(st) == 2 && st[0].State == StateStopped }) {
		t.Fatal("disabled job must stop")
	}
}

func TestStartRejectsInvalid(t *testing.T) {
	s, _ := NewSimWorldReal([]model.Job{mkJob("a", "", func(j *model.Job) { j.Target = model.Target{} })}, 1)
	if err := s.Start(); err == nil {
		t.Fatal("a job without a target must not start")
	}
	if s.Running() {
		t.Fatal("must not be running")
	}
	s2, _ := NewSimWorldReal(nil, 1)
	if err := s2.Start(); err == nil {
		t.Fatal("no jobs must not start")
	}
}

func TestSnapshotRates(t *testing.T) {
	_, s, _ := run(t, []model.Job{mkJob("a", "a.exe", func(j *model.Job) { j.Plan.IntervalMs = 200 })}, 3*time.Second, nil)
	st := s.Snapshot()[0]
	if math.Abs(st.CPSTarget-5) > 0.01 || st.Rounds < 14 {
		t.Fatalf("%+v", st)
	}
}

// ------------------------------------------------------------------ hotkeys

func TestHotkeysEdgeTriggered(t *testing.T) {
	state := map[int]bool{}
	hits := 0
	h := NewHotkeys(func(vk int) bool { return state[vk] }, time.Millisecond)
	h.Bind(0x77, func() { hits++ })
	h.PollOnce()
	state[0x77] = true
	h.PollOnce()
	h.PollOnce()
	if hits != 1 {
		t.Fatalf("held key fires once, got %d", hits)
	}
	state[0x77] = false
	h.PollOnce()
	state[0x77] = true
	h.PollOnce()
	if hits != 2 {
		t.Fatalf("got %d", hits)
	}
}

func TestHotkeyHeldAtBindDoesNotFire(t *testing.T) {
	hits := 0
	h := NewHotkeys(func(int) bool { return true }, time.Millisecond)
	h.Bind(0x77, func() { hits++ })
	h.PollOnce()
	if hits != 0 {
		t.Fatal("must not fire")
	}
}

func TestHotkeyCallbackPanicIsContained(t *testing.T) {
	state := map[int]bool{}
	h := NewHotkeys(func(vk int) bool { return state[vk] }, time.Millisecond)
	ok := false
	h.Bind(0x77, func() { panic("x") })
	h.Bind(0x78, func() { ok = true })
	state[0x77], state[0x78] = true, true
	h.PollOnce()
	if !ok {
		t.Fatal("one bad callback must not block the others")
	}
}

func TestHotkeyComboEdgeTriggered(t *testing.T) {
	state := map[int]bool{}
	comboHits, plainHits := 0, 0
	h := NewHotkeys(func(vk int) bool { return state[vk] }, time.Millisecond)
	h.BindCombo(model.Combo{VK: 0x31, Ctrl: true}, func() { comboHits++ })
	h.Bind(0x77, func() { plainHits++ })
	h.PollOnce()
	if comboHits != 0 || plainHits != 0 {
		t.Fatalf("nothing pressed: combo=%d plain=%d", comboHits, plainHits)
	}
	// Key alone without ctrl must not fire.
	state[0x31] = true
	h.PollOnce()
	if comboHits != 0 {
		t.Fatalf("key without ctrl fired %d", comboHits)
	}
	// Pressing ctrl while the key is already down must not fire (edge is on the base key).
	state[0x11] = true
	h.PollOnce()
	if comboHits != 0 {
		t.Fatalf("ctrl pressed after key down fired %d", comboHits)
	}
	// Release both, then press ctrl+1 together: fires once.
	state[0x31], state[0x11] = false, false
	h.PollOnce()
	state[0x11], state[0x31] = true, true
	h.PollOnce()
	h.PollOnce()
	if comboHits != 1 {
		t.Fatalf("held combo fires once, got %d", comboHits)
	}
	// Release both then press again: fires a second time.
	state[0x31], state[0x11] = false, false
	h.PollOnce()
	state[0x11], state[0x31] = true, true
	h.PollOnce()
	if comboHits != 2 {
		t.Fatalf("got %d", comboHits)
	}
	// Plain binding still fires on its own key.
	state[0x77] = true
	h.PollOnce()
	if plainHits != 1 {
		t.Fatalf("plain got %d", plainHits)
	}
}

func TestHotkeyCombosShareBaseVK(t *testing.T) {
	state := map[int]bool{}
	ctrlHits, altHits := 0, 0
	h := NewHotkeys(func(vk int) bool { return state[vk] }, time.Millisecond)
	h.BindCombo(model.Combo{VK: 0x31, Ctrl: true}, func() { ctrlHits++ })
	h.BindCombo(model.Combo{VK: 0x31, Alt: true}, func() { altHits++ })
	h.PollOnce()
	state[0x11], state[0x31] = true, true // ctrl+1
	h.PollOnce()
	if ctrlHits != 1 || altHits != 0 {
		t.Fatalf("ctrl+1: ctrl=%d alt=%d, want 1 and 0", ctrlHits, altHits)
	}
	state[0x11], state[0x31] = false, false
	h.PollOnce()
	state[0x12], state[0x31] = true, true // alt+1
	h.PollOnce()
	if ctrlHits != 1 || altHits != 1 {
		t.Fatalf("alt+1: ctrl=%d alt=%d, want 1 and 1", ctrlHits, altHits)
	}
}

func TestPacerNeverNegative(t *testing.T) {
	j := mkJob("a", "a.exe", func(j *model.Job) {
		j.Plan.IntervalMs, j.Plan.JitterPct, j.Plan.BurstCount, j.Plan.BurstGapMs = 1, 100, 5, 0
	})
	p := NewPacer(func() model.Plan { return j.Plan }, newRand(1))
	for i := 0; i < 1000; i++ {
		if d, _ := p.Next(); d < 0 {
			t.Fatal("negative delay")
		}
	}
}

// ------------------------------------------------------------------ touch pointer (the bot's own finger)

func touchJob(id, prog string, mut func(*model.Job)) model.Job {
	return mkJob(id, prog, func(j *model.Job) {
		j.Pointer = model.PointerTouch
		if mut != nil {
			mut(j)
		}
	})
}

// gameOnTop: the game window is the foreground window (nothing covers it).
func gameOnTop(s *SimOS, _ *VirtualClock) { s.Fg = SimFirstJob }

func TestTouchTapsWithoutTheMousePath(t *testing.T) {
	ev, _, _ := run(t, []model.Job{touchJob("a", "a.exe", nil)}, time.Second, gameOnTop)
	if n := len(times(ev, "tdown")); n < 6 || n != len(times(ev, "tup")) {
		t.Fatalf("expected balanced taps, got down=%d up=%d", n, len(times(ev, "tup")))
	}
	for _, k := range []string{"down", "up"} {
		if len(times(ev, k)) != 0 {
			t.Fatalf("touch mode must not press the real mouse button (%q)", k)
		}
	}
	if len(times(ev, "move")) != 0 {
		t.Fatal("no glide / move: the cursor is only touched to give it back, and nothing warped it here")
	}
	for _, e := range ev {
		if e.Kind == "tdown" && (e.A != 108+10 || e.B != 130+20) { // window client origin + (10,20)
			t.Fatalf("tap landed at (%d,%d)", e.A, e.B)
		}
	}
}

// Another app in front: the touch job summons the target window for its tap and hands focus back afterwards.
func TestTouchBorrowsFocusAndHandsItBack(t *testing.T) {
	s, sim, vc := NewSimWorld([]model.Job{touchJob("a", "a.exe", nil)}, 7)
	sim.Wins = append(sim.Wins, SimWindow{Window: winapi.Window{HWND: 9, PID: 9, Title: "user app", Program: "other.exe"},
		Client: winapi.Rect{L: 3000, T: 0, R: 3500, B: 500}})
	sim.Fg = 9
	sim.TouchActivates = true
	var mid JobStat
	vc.At(500*time.Millisecond, func() { mid = s.Snapshot()[0] })
	if err := s.RunVirtual(time.Second); err != nil {
		t.Fatal(err)
	}
	ev := sim.Snapshot()
	if len(times(ev, "tdown")) == 0 {
		t.Fatal("must tap on its round even when another app is in front")
	}
	if len(times(ev, "activate")) == 0 {
		t.Fatal("must summon the target window for the round")
	}
	if sim.Fg != 9 {
		t.Fatalf("focus must be handed back to the user's app, got %d", sim.Fg)
	}
	if mid.State != StateRunning || mid.WaitReason != "" {
		t.Fatalf("mid-run snapshot = %+v", mid)
	}
}

// A game covered by the user's app: the round raises the target window so the tap lands on the game, then hands back.
func TestTouchTakesOverCoveredGameForItsRound(t *testing.T) {
	ev, _, sim := run(t, []model.Job{touchJob("a", "a.exe", nil)}, time.Second, func(sim *SimOS, _ *VirtualClock) {
		sim.Wins = append(sim.Wins, SimWindow{Window: winapi.Window{HWND: 9, PID: 9, Title: "user app", Program: "other.exe"},
			Client: winapi.Rect{L: 0, T: 0, R: 1200, B: 900}}) // covers the game's client area
		sim.Fg = 9
	})
	if len(times(ev, "tdown")) == 0 {
		t.Fatal("the round must summon the target and tap the game")
	}
	if n := len(times(ev, "activate")); n < 2 {
		t.Fatalf("expected summon + hand-back activates, got %d", n)
	}
	if sim.Fg != 9 {
		t.Fatalf("focus must be handed back to the user's app, got %d", sim.Fg)
	}
}

func TestTouchSkipsWhenAnotherWindowCoversTheTarget(t *testing.T) {
	ev, s, _ := run(t, []model.Job{touchJob("a", "a.exe", nil)}, 500*time.Millisecond, func(sim *SimOS, _ *VirtualClock) {
		sim.Over = map[uintptr]uintptr{SimFirstJob: SimOwnHWND} // a window that cannot be raised above (e.g. always-on-top)
	})
	if len(times(ev, "tdown")) != 0 {
		t.Fatal("tapped through a window covering the target (that would click another program)")
	}
	if s.Snapshot()[0].Skipped == 0 {
		t.Fatal("covered taps should be counted as skipped")
	}
}

func TestTouchLiftsTheFingerWhenStopped(t *testing.T) {
	j := touchJob("a", "a.exe", func(j *model.Job) { j.Humanness, j.Speed = 1, 1 }) // 35-95 ms holds
	s, sim := NewSimWorldReal([]model.Job{j}, 3)
	sim.SetForeground(SimFirstJob)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	waitFor(func() bool { sim.mu.Lock(); defer sim.mu.Unlock(); return sim.Touch > 0 })
	s.Stop()
	sim.mu.Lock()
	defer sim.mu.Unlock()
	if sim.Touch != 0 {
		t.Fatalf("a finger is still down after Stop (%d)", sim.Touch)
	}
}

func TestTouchJobWithKeyboardStepNeedsTheTargetInFront(t *testing.T) {
	j := touchJob("a", "a.exe", func(j *model.Job) {
		j.Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(10), Y: model.Ptr(20)}, {Kind: "key", Key: "e"}}
	})
	ev, _, sim := run(t, []model.Job{j}, 300*time.Millisecond, nil)
	if len(times(ev, "key_down")) == 0 || len(times(ev, "tdown")) == 0 {
		t.Fatal("both the tap and the key press should happen")
	}
	// Every round borrows the target (keys go to the foreground window) and hands focus back to our window.
	if len(times(ev, "activate")) == 0 {
		t.Fatal("must summon the target before sending keys/taps")
	}
	if sim.Fg != SimOwnHWND {
		t.Fatalf("focus must be handed back to our window, got %d", sim.Fg)
	}
}

// ------------------------------------------------------------------ drag and aimed scroll

func TestTouchDragPressesMovesAndReleases(t *testing.T) {
	j := touchJob("a", "a.exe", func(j *model.Job) {
		j.Plan.IntervalMs = 2000
		j.Plan.Steps = []model.Step{{Kind: "drag", X: model.Ptr(100), Y: model.Ptr(100), X2: model.Ptr(400), Y2: model.Ptr(250), Ms: 320}}
	})
	ev, s, _ := run(t, []model.Job{j}, time.Second, gameOnTop)
	var down, up *Event
	moves := 0
	for i := range ev {
		switch ev[i].Kind {
		case "tdown":
			down = &ev[i]
		case "tmove":
			moves++
		case "tup":
			up = &ev[i]
		case "down", "up":
			t.Fatal("a left drag must use the touch pointer, not the real mouse button")
		}
	}
	if down == nil || up == nil || moves < 8 {
		t.Fatalf("drag incomplete: down=%v up=%v moves=%d", down, up, moves)
	}
	if down.A != 108+100 || down.B != 130+100 || up.A != 108+400 || up.B != 130+250 { // client origin (108,130)
		t.Fatalf("drag went from (%d,%d) to (%d,%d)", down.A, down.B, up.A, up.B)
	}
	if ms(up.T-down.T) < 280 {
		t.Fatalf("a 320 ms drag lasted only %.0f ms", ms(up.T-down.T))
	}
	if s.Snapshot()[0].Clicks == 0 {
		t.Fatal("a drag counts as an action")
	}
}

func TestRightDragUsesTheRealMouseAndGivesTheCursorBack(t *testing.T) {
	j := touchJob("a", "a.exe", func(j *model.Job) {
		j.Plan.IntervalMs = 2000
		j.Plan.Steps = []model.Step{{Kind: "drag", Button: "right", X: model.Ptr(100), Y: model.Ptr(100), X2: model.Ptr(300), Y2: model.Ptr(100), Ms: 160}}
	})
	ev, _, sim := run(t, []model.Job{j}, time.Second, func(s *SimOS, c *VirtualClock) { gameOnTop(s, c); s.Cursor = [2]int{2000, 1000} })
	if len(times(ev, "down")) == 0 || len(times(ev, "down")) != len(times(ev, "up")) {
		t.Fatal("a right drag needs the real mouse button, balanced down/up")
	}
	if x, y := sim.CursorPos(); x != 2000 || y != 1000 {
		t.Fatalf("the user's cursor must be given back, it is at (%d,%d)", x, y)
	}
}

func TestDragLastActionHasNoDuplicatePosition(t *testing.T) {
	j := mkJob("a", "a.exe", func(j *model.Job) {
		j.Plan.IntervalMs = 2000
		j.Plan.Steps = []model.Step{{Kind: "drag", X: model.Ptr(100), Y: model.Ptr(100), X2: model.Ptr(400), Y2: model.Ptr(250), Ms: 320}}
	})
	_, s, sim := run(t, []model.Job{j}, time.Second, nil)
	client := sim.Wins[1].Client
	x1, y1, x2, y2 := client.L+100, client.T+100, client.L+400, client.T+250
	want := fmt.Sprintf("ลาก (%d,%d)→(%d,%d)", x1, y1, x2, y2)
	if got := s.Snapshot()[0].LastAction; got != want {
		t.Fatalf("LastAction = %q, want %q (end point must appear once)", got, want)
	}
}

func TestScrollIsAimedAtTheGameAndCursorGivenBack(t *testing.T) {
	j := touchJob("a", "a.exe", func(j *model.Job) {
		j.Plan.IntervalMs = 2000
		j.Plan.Steps = []model.Step{{Kind: "scroll", Steps: -3}}
	})
	ev, _, sim := run(t, []model.Job{j}, time.Second, func(s *SimOS, c *VirtualClock) { gameOnTop(s, c); s.Cursor = [2]int{2000, 1000} })
	wheels := times(ev, "wheel")
	if len(wheels) < 3 {
		t.Fatalf("expected 3 wheel notches, got %d", len(wheels))
	}
	var aimed bool
	for _, e := range ev {
		if e.Kind == "move" && e.A == 108+884/2 && e.B == 130+562/2 { // middle of the fake client area
			aimed = true
		}
	}
	if !aimed {
		t.Fatal("the cursor must be aimed at the middle of the game window before turning the wheel")
	}
	if x, y := sim.CursorPos(); x != 2000 || y != 1000 {
		t.Fatalf("the user's cursor must be given back, it is at (%d,%d)", x, y)
	}
}

// ------------------------------------------------------------------ Android emulator (adb): the bot's own pointer

func adbWorld(t *testing.T, j model.Job, d time.Duration, dev *SimADB) (*SimOS, *Scheduler) {
	t.Helper()
	vc := NewVirtualClock()
	sim := NewSimOS(vc)
	sim.Fg = 9 // the user is busy in some other window; the bot must leave all of that alone
	sim.Wins = append(sim.Wins, SimWindow{Window: winapi.Window{HWND: 9, PID: 9, Title: "user", Program: "other.exe"}, Client: winapi.Rect{R: 800, B: 600}})
	s := New(Options{OS: sim, Clock: vc, ADB: dev, Seed: 5})
	s.SetJobs([]model.Job{j})
	if err := s.RunVirtual(d); err != nil {
		t.Fatal(err)
	}
	return sim, s
}

func adbJob(steps ...model.Step) model.Job {
	j := model.DefaultJob("a", "Android", "#fff")
	j.Humanness, j.Speed = 0, 1
	j.Target = model.Target{ADB: "127.0.0.1:5555"}
	j.Plan.Steps = steps
	j.Plan.IntervalMs = 200
	return j
}

func TestADBJobNeverTouchesThePCMouseFocusOrKeyboard(t *testing.T) {
	dev := &SimADB{W: 1080, H: 1920}
	sim, s := adbWorld(t, adbJob(
		model.Step{Kind: "click", X: model.Ptr(540), Y: model.Ptr(900)},
		model.Step{Kind: "drag", X: model.Ptr(100), Y: model.Ptr(1000), X2: model.Ptr(900), Y2: model.Ptr(1000), Ms: 300},
		model.Step{Kind: "scroll", Steps: 2},
		model.Step{Kind: "key", Key: "a"},
	), time.Second, dev)
	ev := dev.Snapshot()
	joined := strings.Join(ev, "|")
	for _, want := range []string{"tap 540 900", "swipe 100 1000 900 1000 300", "key 29"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, ev)
		}
	}
	if !strings.Contains(joined, "swipe 540 960 540 1420 180") { // wheel +2 = finger down by 2*12% of the height (230 px per notch)
		t.Fatalf("scroll should be a vertical swipe from the middle: %v", ev)
	}
	if n := len(sim.Snapshot()); n != 0 {
		t.Fatalf("the PC must see no input at all (mouse, touch, keys, focus changes), got %d events: %v", n, sim.Snapshot())
	}
	if sim.Fg != 9 {
		t.Fatal("focus moved")
	}
	if st := s.Snapshot()[0]; st.Clicks < 4 || st.State == StateWaiting {
		t.Fatalf("%+v", st)
	}
}

func TestADBPointOutsideTheScreenIsSkipped(t *testing.T) {
	dev := &SimADB{W: 1080, H: 1920}
	_, s := adbWorld(t, adbJob(model.Step{Kind: "click", X: model.Ptr(5000), Y: model.Ptr(10)}), 500*time.Millisecond, dev)
	if len(dev.Snapshot()) != 0 || s.Snapshot()[0].Skipped == 0 {
		t.Fatal("a point outside the Android screen must be skipped")
	}
}

func TestADBDeviceOfflineWaitsWithTheReason(t *testing.T) {
	dev := &SimADB{SizeEr: errors.New("adb: device offline")}
	vc := NewVirtualClock()
	s := New(Options{OS: NewSimOS(vc), Clock: vc, ADB: dev, Seed: 5})
	s.SetJobs([]model.Job{adbJob(model.Step{Kind: "click", X: model.Ptr(1), Y: model.Ptr(1)})})
	if err := s.RunVirtual(time.Second); err != nil {
		t.Fatal(err)
	}
	if len(dev.Snapshot()) != 0 {
		t.Fatal("no input to an unreachable device")
	}
}

// ------------------------------------------------------------------ triggers: hotkey toggle and once burst

func statOf(t *testing.T, stats []JobStat, id string) JobStat {
	t.Helper()
	for _, st := range stats {
		if st.ID == id {
			return st
		}
	}
	t.Fatalf("job %q not in snapshot", id)
	return JobStat{}
}

func TestToggleJobRunsOnlyThatJob(t *testing.T) {
	g := mkJob("g", "g.exe", nil)
	h := mkJob("h", "h.exe", func(j *model.Job) { j.Trigger, j.Hotkey = model.TriggerHotkey, "ctrl+2" })
	s, sim, vc := NewSimWorld([]model.Job{g, h}, 7)
	sim.Fg = SimFirstJob
	var midH JobStat
	vc.At(100*time.Millisecond, func() {
		sim.SetForeground(SimFirstJob + 1)
		if on, err := s.ToggleJob("h"); err != nil || !on {
			t.Fatalf("ToggleJob h on: on=%v err=%v", on, err)
		}
		vc.At(300*time.Millisecond, func() { midH = statOf(t, s.Snapshot(), "h") })
	})
	if err := s.RunVirtual(600 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	ev := sim.Snapshot()
	hs, gs := statOf(t, s.Snapshot(), "h"), statOf(t, s.Snapshot(), "g")
	if hs.Clicks == 0 || hs.Rounds == 0 {
		t.Fatalf("hotkey job should run once toggled on: %+v", hs)
	}
	if midH.State != StateRunning {
		t.Fatalf("hotkey job state mid-run = %q, want running", midH.State)
	}
	if gs.Clicks == 0 {
		t.Fatalf("global job should keep clicking: %+v", gs)
	}
	client := sim.Wins[2].Client
	wantX, wantY := client.L+10, client.T+20
	n := 0
	for _, e := range ev {
		if e.Kind == "down" && e.A == wantX && e.B == wantY {
			n++
		}
	}
	if n != hs.Clicks {
		t.Fatalf("h clicks on its own window = %d, snapshot clicks = %d", n, hs.Clicks)
	}
	if len(times(ev, "down")) != gs.Clicks+hs.Clicks {
		t.Fatalf("total downs %d != g %d + h %d", len(times(ev, "down")), gs.Clicks, hs.Clicks)
	}
}

func TestToggleJobStops(t *testing.T) {
	g := mkJob("g", "g.exe", nil)
	h := mkJob("h", "h.exe", func(j *model.Job) { j.Trigger, j.Hotkey = model.TriggerHotkey, "ctrl+2" })
	s, sim, vc := NewSimWorld([]model.Job{g, h}, 7)
	sim.Fg = SimFirstJob
	clicksAtOff := -1
	vc.At(100*time.Millisecond, func() {
		sim.SetForeground(SimFirstJob + 1)
		if on, err := s.ToggleJob("h"); err != nil || !on {
			t.Fatalf("ToggleJob h on: on=%v err=%v", on, err)
		}
	})
	vc.At(400*time.Millisecond, func() {
		on, err := s.ToggleJob("h")
		if err != nil || on {
			t.Fatalf("ToggleJob h off: on=%v err=%v", on, err)
		}
		clicksAtOff = statOf(t, s.Snapshot(), "h").Clicks
	})
	if err := s.RunVirtual(900 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	hs := statOf(t, s.Snapshot(), "h")
	if hs.State != StateStopped || hs.NextInMs != -1 {
		t.Fatalf("h after toggle off: %+v", hs)
	}
	if clicksAtOff <= 0 {
		t.Fatalf("h must have clicked before being toggled off (captured %d)", clicksAtOff)
	}
	if hs.Clicks != clicksAtOff {
		t.Fatalf("h clicked after toggle off: captured %d, final %d", clicksAtOff, hs.Clicks)
	}
	client := sim.Wins[2].Client
	wantX, wantY := client.L+10, client.T+20
	for _, e := range sim.Snapshot() {
		if e.Kind == "down" && e.A == wantX && e.B == wantY && ms(e.T) > 400 {
			t.Fatalf("h click at %.1fms after toggle off", ms(e.T))
		}
	}
}

func TestToggleJobErrors(t *testing.T) {
	g := mkJob("g", "g.exe", nil)
	h := mkJob("h", "h.exe", func(j *model.Job) { j.Trigger, j.Hotkey = model.TriggerHotkey, "ctrl+2" })
	off := mkJob("off", "off.exe", func(j *model.Job) {
		j.Enabled = false
		j.Trigger, j.Hotkey = model.TriggerHotkey, "ctrl+3"
	})
	s, _, _ := NewSimWorld([]model.Job{g, h, off}, 7)
	cases := []struct{ id, want string }{
		{"missing", "ไม่พบงานนี้"},
		{"off", "งานนี้ปิดใช้งานอยู่"},
		{"g", "งานนี้ไม่ได้ตั้งโหมดกดปุ่มลัด (hotkey)"},
	}
	for _, c := range cases {
		on, err := s.ToggleJob(c.id)
		if err == nil || on || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("ToggleJob(%q) = (%v, %v), want error containing %q", c.id, on, err, c.want)
		}
	}
}

func TestPressJobRunsBurstThenStops(t *testing.T) {
	g := mkJob("g", "g.exe", nil)
	h := mkJob("h", "h.exe", func(j *model.Job) {
		j.Trigger, j.Hotkey = model.TriggerOnce, "ctrl+1"
		j.Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(10), Y: model.Ptr(20)}}
		j.Plan.BurstCount, j.Plan.BurstGapMs, j.Plan.IntervalMs = 3, 50, 10000
		j.Humanness = 0
	})
	s, sim, vc := NewSimWorld([]model.Job{g, h}, 7)
	sim.Fg = SimFirstJob
	vc.At(100*time.Millisecond, func() {
		sim.SetForeground(SimFirstJob + 1)
		if started, err := s.PressJob("h"); err != nil || !started {
			t.Fatalf("PressJob h: started=%v err=%v", started, err)
		}
	})
	vc.At(150*time.Millisecond, func() {
		if started, err := s.PressJob("h"); err != nil || started {
			t.Fatalf("second PressJob h = (%v, %v), want (false, nil)", started, err)
		}
	})
	if err := s.RunVirtual(700 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	hs := statOf(t, s.Snapshot(), "h")
	if hs.Rounds != 3 || hs.State != StateStopped || hs.NextInMs != -1 {
		t.Fatalf("once job after burst: %+v", hs)
	}
	client := sim.Wins[2].Client
	wantX, wantY := client.L+10, client.T+20
	var ts []float64
	for _, e := range sim.Snapshot() {
		if e.Kind == "down" && e.A == wantX && e.B == wantY {
			ts = append(ts, ms(e.T))
		}
	}
	if len(ts) != 3 {
		t.Fatalf("once job clicks = %d (%v), want exactly 3", len(ts), ts)
	}
	bg := gaps(ts)
	for _, gp := range bg {
		if gp < 40 || gp > 200 {
			t.Fatalf("burst gaps %v not near BurstGapMs=50 (clicks at %v)", bg, ts)
		}
	}
}

func TestPressJobErrors(t *testing.T) {
	g := mkJob("g", "g.exe", nil)
	hk := mkJob("hk", "hk.exe", func(j *model.Job) { j.Trigger, j.Hotkey = model.TriggerHotkey, "ctrl+2" })
	off := mkJob("off", "off.exe", func(j *model.Job) {
		j.Enabled = false
		j.Trigger, j.Hotkey = model.TriggerOnce, "ctrl+3"
	})
	s, _, _ := NewSimWorld([]model.Job{g, hk, off}, 7)
	cases := []struct{ id, want string }{
		{"missing", "ไม่พบงานนี้"},
		{"hk", "งานนี้ไม่ได้ตั้งโหมดกดครั้งเดียว (once)"},
		{"g", "งานนี้ไม่ได้ตั้งโหมดกดครั้งเดียว (once)"},
		{"off", "งานนี้ปิดใช้งานอยู่"},
	}
	for _, c := range cases {
		started, err := s.PressJob(c.id)
		if err == nil || started || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("PressJob(%q) = (%v, %v), want error containing %q", c.id, started, err, c.want)
		}
	}
}

func TestStartSkipsHotkeyAndOnceJobs(t *testing.T) {
	g := mkJob("g", "a.exe", nil)
	h := mkJob("h", "b.exe", func(j *model.Job) { j.Trigger, j.Hotkey = model.TriggerHotkey, "ctrl+2" })
	o := mkJob("o", "c.exe", func(j *model.Job) { j.Trigger, j.Hotkey = model.TriggerOnce, "ctrl+1" })
	_, s, _ := run(t, []model.Job{g, h, o}, 400*time.Millisecond, nil)
	gs, hs, os := statOf(t, s.Snapshot(), "g"), statOf(t, s.Snapshot(), "h"), statOf(t, s.Snapshot(), "o")
	if gs.Clicks == 0 {
		t.Fatalf("global job must click: %+v", gs)
	}
	if hs.Clicks != 0 || hs.State != StateStopped || os.Clicks != 0 || os.State != StateStopped {
		t.Fatalf("hotkey/once jobs must not run on Start: h=%+v o=%+v", hs, os)
	}
}

func TestStartErrorsWhenNoGlobalJob(t *testing.T) {
	h := mkJob("h", "h.exe", func(j *model.Job) { j.Trigger, j.Hotkey = model.TriggerHotkey, "ctrl+2" })
	s, _ := NewSimWorldReal([]model.Job{h}, 3)
	err := s.Start()
	if err == nil || !strings.Contains(err.Error(), "ไม่มีงานโหมดเริ่มพร้อมกันที่เปิดใช้งาน") {
		t.Fatalf("Start with only a hotkey job = %v", err)
	}
	if s.Running() {
		t.Fatal("must not be running")
	}
}

func TestStopClearsHotkeyJob(t *testing.T) {
	h := mkJob("h", "h.exe", func(j *model.Job) { j.Trigger, j.Hotkey = model.TriggerHotkey, "ctrl+2" })
	s, sim := NewSimWorldReal([]model.Job{h}, 3)
	t.Cleanup(s.Stop)
	sim.SetForeground(SimFirstJob)
	if on, err := s.ToggleJob("h"); err != nil || !on {
		t.Fatalf("ToggleJob h: on=%v err=%v", on, err)
	}
	if !waitFor(func() bool { return statOf(t, s.Snapshot(), "h").Clicks > 0 }) {
		t.Fatal("hotkey job never clicked")
	}
	s.Stop()
	if s.Running() {
		t.Fatal("still running after Stop")
	}
	st := statOf(t, s.Snapshot(), "h")
	if st.State != StateStopped || st.NextInMs != -1 {
		t.Fatalf("after Stop: %+v", st)
	}
	if err := s.Start(); err == nil || !strings.Contains(err.Error(), "ไม่มีงานโหมดเริ่มพร้อมกันที่เปิดใช้งาน") {
		t.Fatalf("Start with no global job = %v", err)
	}
	if on, err := s.ToggleJob("h"); err != nil || !on {
		t.Fatalf("ToggleJob h after Stop: on=%v err=%v", on, err)
	}
	if !waitFor(func() bool { return statOf(t, s.Snapshot(), "h").Clicks > 0 }) {
		t.Fatal("hotkey job did not start a fresh run after Stop")
	}
	s.Stop()
}
