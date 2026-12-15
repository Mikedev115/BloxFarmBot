package main

import (
	"fmt"
	"math"
	"time"

	"bloxfarmbot/internal/engine"
	"bloxfarmbot/internal/model"
	"bloxfarmbot/internal/winapi"
)

// robloxCheck runs the real scheduler against the real Roblox window for a few seconds: guarded clicks at one point
// near the window centre (no keys), sampling the cursor to see whether the game pulls it away (shift-lock / mouse-lock).
func robloxCheck(seconds int) {
	var w winapi.Window
	fmt.Println("waiting up to 60 s for Roblox to be the foreground window …")
	for i := 0; i < 600; i++ {
		if fg := winapi.Foreground(); fg.Program == "RobloxPlayerBeta.exe" {
			w = fg
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if w.HWND == 0 {
		fmt.Println("Roblox never became foreground — nothing sent")
		return
	}
	time.Sleep(500 * time.Millisecond)
	cr, _ := winapi.ClientRect(w.HWND)
	x, y := cr.W()/2+120, cr.H()/2+60 // window-relative, a little off-centre
	fmt.Printf("target window %q client %v ; clicking at client (%d,%d)\n", w.Title, cr, x, y)

	j := model.DefaultJob("rb", "Roblox", "#8FB8AE")
	j.Target = model.Target{Program: "RobloxPlayerBeta.exe"}
	j.Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(x), Y: model.Ptr(y)}}
	j.Plan.IntervalMs = 200
	var clicks []engine.Action
	s := engine.New(engine.Options{Log: func(m string) { fmt.Println("  log:", m) },
		OnAction: func(a engine.Action) { clicks = append(clicks, a) },
		Setup:    func() func() { return winapi.HighResTimer(1) }})
	s.SetJobs([]model.Job{j})
	if err := s.Start(); err != nil {
		fmt.Println("start:", err)
		return
	}
	wantX, wantY := cr.L+x, cr.T+y
	var worst float64
	var samples, off int
	end := time.Now().Add(time.Duration(seconds) * time.Second)
	for time.Now().Before(end) {
		time.Sleep(100 * time.Millisecond)
		cx, cy := winapi.CursorPos()
		d := math.Hypot(float64(cx-wantX), float64(cy-wantY))
		samples++
		if d > 8 {
			off++
		}
		worst = math.Max(worst, d)
	}
	st := s.Snapshot()[0]
	s.Stop()
	fgAfter := winapi.Foreground()
	moved := 0
	fmt.Printf("\nwanted (%d,%d); click landings that missed:\n", wantX, wantY)
	for i, c := range clicks {
		if d := math.Hypot(float64(c.X-wantX), float64(c.Y-wantY)); d > 8 {
			moved++
			fmt.Printf("  #%-2d landed (%d,%d)  off by (%+d,%+d) = %.0f px\n", i+1, c.X, c.Y, c.X-wantX, c.Y-wantY, d)
		}
	}
	fmt.Printf("\nresult: state=%s rounds=%d clicks=%d skipped=%d late=%d  real %.1f/s (target %.1f)\n", st.State, st.Rounds, st.Clicks, st.Skipped, st.Late, st.CPSAvg, st.CPSTarget)
	fmt.Printf("cursor sampled %d times: %d off-target (>8px), worst distance %.0f px ; clicks that landed >8px away: %d of %d\n", samples, off, worst, moved, len(clicks))
	fmt.Printf("foreground after run: %q (%s)\n", fgAfter.Title, fgAfter.Program)
}
